/*
Licensed to the Apache Software Foundation (ASF) under one or more
contributor license agreements.  See the NOTICE file distributed with
this work for additional information regarding copyright ownership.
The ASF licenses this file to You under the Apache License, Version 2.0
(the "License"); you may not use this file except in compliance with
the License.  You may obtain a copy of the License at

   http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package monitor

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/camel-tooling/camel-monitor-operator/pkg/apis/camel/v1alpha1"
	"github.com/camel-tooling/camel-monitor-operator/pkg/client"
	"github.com/camel-tooling/camel-monitor-operator/pkg/controller/synthetic"
	"github.com/camel-tooling/camel-monitor-operator/pkg/platform"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime/pkg/client"
)

// NewMonitorAction returns an action that monitors the App.
func NewMonitorAction(c client.Client, hasPrometheusCRDs, hasGrafanaCRDs bool) Action {
	return &monitorAction{
		client:            c,
		hasPrometheusCRDs: hasPrometheusCRDs,
		hasGrafanaCRDs:    hasGrafanaCRDs,
	}
}

type monitorAction struct {
	baseAction

	// We cache the discovery call for performance reasons
	hasPrometheusCRDs bool
	hasGrafanaCRDs    bool
}

func (action *monitorAction) Name() string {
	return "monitor"
}

func (action *monitorAction) CanHandle(cmon *v1alpha1.CamelMonitor) bool {
	return true
}

//nolint:nestif
func (action *monitorAction) Handle(ctx context.Context, cmon *v1alpha1.CamelMonitor) (*v1alpha1.CamelMonitor, error) {
	action.L.Infof("Monitoring App with status %s", cmon.Status.Phase)

	objOwner, err := lookupObject(ctx, action.client,
		cmon.Annotations[v1alpha1.MonitorImportedKindLabel], cmon.Namespace, cmon.Annotations[v1alpha1.MonitorImportedNameLabel])
	if err != nil {
		return nil, err
	}

	if objOwner == nil {
		deleteErr := action.client.Delete(ctx, cmon)
		if deleteErr != nil && !k8serrors.IsNotFound(deleteErr) {
			return nil, deleteErr
		}

		return nil, fmt.Errorf("baking deployment object does not exist for App %s/%s", cmon.Namespace, cmon.Name)
	}

	nonManagedApp, err := synthetic.NonManagedCamelMonitorlicationFactory(*objOwner)
	if err != nil {
		return nil, err
	}

	targetApp := cmon.DeepCopy()
	targetApp.ImportCamelAnnotations(nonManagedApp.GetAnnotations())
	obsConf := synthetic.GetAppObservabilityConf(targetApp)
	// Important: we keep any previous existing info, so that, in case of scaling to 0
	// we maintain the latest scraped information available.
	// The conditions are kept as well: they are updated in place (see AddCondition), so that their transition time
	// changes only when their status changes. Those that do not apply in this cycle are removed (see RemoveCondition).
	targetApp.Status = v1alpha1.CamelMonitorStatus{
		RuntimeSummary:   cmon.Status.RuntimeSummary,
		AverageDeviation: cmon.Status.AverageDeviation.DeepCopy(),
		Conditions:       targetApp.Status.Conditions,
	}

	deployImage := nonManagedApp.GetAppImage()
	appPhase := nonManagedApp.GetAppPhase(ctx, action.client)
	targetApp.Status.Phase = appPhase
	targetApp.Status.Image = deployImage

	pods, err := nonManagedApp.GetPods(ctx, action.client, obsConf)
	if err != nil {
		return targetApp, err
	}

	targetApp.Status.Pods = pods
	targetApp.Status.Replicas = nonManagedApp.GetReplicas()

	if pods != nil {
		// Actual runtime summary
		targetRuntimeSummary := getRuntimeSummary(pods)
		if targetRuntimeSummary != nil {
			targetApp.Status.RuntimeSummary = targetRuntimeSummary
			checkVersionUpgrade(ctx, targetRuntimeSummary, &targetApp.Status)
		}

		// Previous runtime summary (so we can calculate the diff)
		appRuntimeInfo := getRuntimeSummary(cmon.Status.Pods)
		if appRuntimeInfo != nil && targetRuntimeSummary != nil {
			pollingInterval := getPollingInterval(targetApp)
			sliErrPerc := getSLIExchangeErrorThreshold(targetApp)
			sliWarnPerc := getSLIExchangeWarningThreshold(targetApp)
			targetApp.Status.SuccessRate = getSLIExchangeSuccessRate(*appRuntimeInfo, *targetRuntimeSummary, &pollingInterval, sliErrPerc, sliWarnPerc)

			samplingInterval := getSamplingInterval(cmon.Status.LastMonitoredTime, pollingInterval)
			sliDevErrPerc := getSLIExchangeDeviationErrorThreshold(targetApp)
			sliDevWarnPerc := getSLIExchangeDeviationWarningThreshold(targetApp)
			targetApp.Status.AverageDeviation = getSLIExchangeAverageDeviation(
				*appRuntimeInfo,
				*targetRuntimeSummary,
				cmon.Status.AverageDeviation,
				&samplingInterval,
				sliDevErrPerc,
				sliDevWarnPerc,
			)
		}

		if action.prometheusPodMonitorEnabled() {
			err := addPrometheusPodMonitor(ctx, action.client, targetApp, nonManagedApp.GetMatchLabelsSelector())
			if err != nil {
				return targetApp, err
			}
		}

		if action.grafanaDashboardEnabled() {
			err := addGrafanaDashboard(ctx, action.client, targetApp, nonManagedApp.GetResourcesLimits())
			if err != nil {
				return targetApp, err
			}
		}
	}

	// The conditions of the optional features are removed only if the feature is disabled. They are not removed when
	// there is no Pod, as the application can scale up at any point and they are evaluated again.
	action.removeDisabledFeaturesConditions(&targetApp.Status)

	nonManagedApp.SetMonitoringCondition(cmon, targetApp, pods)

	targetApp.Status.LastMonitoredTime = new(metav1.Now())

	return targetApp, nil
}

func (action *monitorAction) prometheusPodMonitorEnabled() bool {
	return action.hasPrometheusCRDs && platform.GetCreatePrometheusPodMonitor() == "true"
}

func (action *monitorAction) grafanaDashboardEnabled() bool {
	return action.hasGrafanaCRDs && platform.GetCreateGrafanaDashboard() == "true"
}

func versionUpgradeCheckEnabled() bool {
	return platform.GetCheckVersionUpgrade() == "true"
}

// removeDisabledFeaturesConditions removes the conditions of the optional features which are not enabled.
func (action *monitorAction) removeDisabledFeaturesConditions(status *v1alpha1.CamelMonitorStatus) {
	if !versionUpgradeCheckEnabled() {
		status.RemoveCondition(v1alpha1.ConditionTypeUpgradeAvailable)
	}

	if !action.prometheusPodMonitorEnabled() {
		status.RemoveCondition(v1alpha1.ConditionTypePrometheusPodMonitor)
	}

	if !action.grafanaDashboardEnabled() {
		status.RemoveCondition(v1alpha1.ConditionTypeGrafanaDashboard)
	}
}

func lookupObject(ctx context.Context, c client.Client, kind, ns string, name string) (*ctrl.Object, error) {
	var obj ctrl.Object

	switch kind {
	case "Deployment":
		obj = &appsv1.Deployment{
			Kind:       kind,
			APIVersion: corev1.SchemeGroupVersion.String(),
			Namespace:  ns,
			Name:       name,
		}
	case "CronJob":
		obj = &batchv1.CronJob{
			Kind:       kind,
			APIVersion: batchv1.SchemeGroupVersion.String(),
			Namespace:  ns,
			Name:       name,
		}
	default:
		return nil, fmt.Errorf("cannot manage Camel application of type %s", kind)
	}

	key := ctrl.ObjectKey{
		Namespace: ns,
		Name:      name,
	}

	err := c.Get(ctx, key, obj)
	if err != nil && k8serrors.IsNotFound(err) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}

	return &obj, nil
}

func getRuntimeSummary(pods []v1alpha1.PodInfo) *v1alpha1.RuntimeInfo {
	runtimeInfo := v1alpha1.RuntimeInfo{
		Exchange: &v1alpha1.ExchangeInfo{},
	}

	for _, pod := range pods {
		// Collect runtime information only once
		if runtimeInfo.RuntimeProvider == "" && pod.Runtime != nil {
			runtimeInfo.RuntimeProvider = pod.Runtime.RuntimeProvider
			runtimeInfo.RuntimeVersion = pod.Runtime.RuntimeVersion
			runtimeInfo.CamelVersion = pod.Runtime.CamelVersion
		}
		// Sum all the exchanges processed
		if pod.Runtime != nil && pod.Runtime.Exchange != nil {
			runtimeInfo.Exchange.Total += pod.Runtime.Exchange.Total
			runtimeInfo.Exchange.Failed += pod.Runtime.Exchange.Failed
			runtimeInfo.Exchange.Pending += pod.Runtime.Exchange.Pending
			runtimeInfo.Exchange.Succeeded += pod.Runtime.Exchange.Succeeded

			// Set the major timestamp
			if pod.Runtime.Exchange.LastTimestamp != nil {
				if runtimeInfo.Exchange.LastTimestamp == nil || pod.Runtime.Exchange.LastTimestamp.After(runtimeInfo.Exchange.LastTimestamp.Time) {
					runtimeInfo.Exchange.LastTimestamp = pod.Runtime.Exchange.LastTimestamp
				}
			}
		}
	}

	if runtimeInfo.RuntimeProvider == "" && runtimeInfo.Exchange.Total == 0 {
		// Likely there was no available metric at all
		return nil
	}

	return &runtimeInfo
}

func checkVersionUpgrade(ctx context.Context, runtimeInfo *v1alpha1.RuntimeInfo, targetAppStatus *v1alpha1.CamelMonitorStatus) {
	if runtimeInfo.RuntimeProvider == "" || !versionUpgradeCheckEnabled() {
		return
	}

	var (
		mavenMeta      MavenMetadata
		currentVersion string
		err            error
	)

	// Fetch the latest BOM version for the runtime and select the local version to compare against.
	// Each runtime BOM uses its own versioning scheme matching RuntimeVersion:
	//   - Quarkus: quarkus-camel-bom versioned as the Quarkus platform (e.g. 3.40.1)
	//   - Spring-Boot: camel-spring-boot-bom versioned as Camel (e.g. 4.22.1)
	//   - Main: camel-bom versioned as Camel (e.g. 4.22.1)
	switch runtimeInfo.RuntimeProvider {
	case "Quarkus":
		mavenMeta, err = GetCamelQuarkusMetadata(ctx)
		currentVersion = runtimeInfo.RuntimeVersion
	case "Spring-Boot":
		mavenMeta, err = GetCamelSpringBootMetadata(ctx)
		currentVersion = runtimeInfo.CamelVersion
	case "Main":
		mavenMeta, err = GetCamelMainMetadata(ctx)
		currentVersion = runtimeInfo.RuntimeVersion
	default:
		err = errors.New("unknown runtime provider " + runtimeInfo.RuntimeProvider)
	}

	conditionType := v1alpha1.ConditionTypeUpgradeAvailable
	statusCondition := metav1.ConditionFalse
	reason := "UpToDate"
	message := "runtime version is up to date with latest release"

	if err != nil {
		statusCondition = metav1.ConditionUnknown
		reason = "FetchingError"
		message = "could not fetch repository: " + err.Error()
	} else if mavenMeta.Versioning.Release != "" && mavenMeta.Versioning.Release != currentVersion {
		statusCondition = metav1.ConditionTrue
		reason = "NewVersionAvailable"
		message = "New Camel " + runtimeInfo.RuntimeProvider + " runtime version " + mavenMeta.Versioning.Release + " is available"
	}

	targetAppStatus.AddCondition(metav1.Condition{
		Type:    conditionType,
		Status:  statusCondition,
		Reason:  reason,
		Message: message,
	})
}

func getSLIExchangeSuccessRate(app, target v1alpha1.RuntimeInfo, pollingInteval *time.Duration, sliErrPerc, sliWarnPerc int) *v1alpha1.SLIExchangeSuccessRate {
	var failureRate float64

	sliExchangeSuccessRate := v1alpha1.SLIExchangeSuccessRate{
		SamplingIntervalDuration: pollingInteval,
	}

	totalLastInterval := target.Exchange.Total - app.Exchange.Total

	failedLastInterval := target.Exchange.Failed - app.Exchange.Failed
	if totalLastInterval > 0 {
		failureRate = float64(failedLastInterval) / float64(totalLastInterval) * 100
		successRate := 100 - failureRate
		sliExchangeSuccessRate.SuccessPercentage = strconv.FormatFloat(successRate, 'f', 2, 64)
	}

	if totalLastInterval >= 0 {
		sliExchangeSuccessRate.SamplingIntervalTotal = totalLastInterval
	}

	if failedLastInterval >= 0 {
		sliExchangeSuccessRate.SamplingIntervalFailed = failedLastInterval
	}

	switch {
	case failureRate > float64(sliErrPerc):
		sliExchangeSuccessRate.Status = v1alpha1.SLIExchangeStatusError
	case failureRate > float64(sliWarnPerc):
		sliExchangeSuccessRate.Status = v1alpha1.SLIExchangeStatusWarning
	case totalLastInterval > 0:
		// Do not mark as successful until at least one exchange has occurred.
		sliExchangeSuccessRate.Status = v1alpha1.SLIExchangeStatusSuccess
	}

	if target.Exchange.LastTimestamp != nil {
		sliExchangeSuccessRate.LastTimestamp = target.Exchange.LastTimestamp
	}

	return &sliExchangeSuccessRate
}

const (
	// sliDeviationEMAAlpha is the smoothing factor for the exponential moving average of TPM.
	sliDeviationEMAAlpha = 0.2
	// sliDeviationMinWarmupSamples is the minimum number of samples required before evaluating Warning/Error status.
	sliDeviationMinWarmupSamples = 5
)

// getSamplingInterval returns the real time elapsed since the last monitoring cycle, so that the TPM stays correct
// even when a cycle is delayed (shuffle, operator restart). It falls back to the polling interval when unknown.
func getSamplingInterval(lastMonitoredTime *metav1.Time, fallback time.Duration) time.Duration {
	if lastMonitoredTime != nil {
		elapsed := time.Since(lastMonitoredTime.Time)
		if elapsed > 0 {
			return elapsed
		}
	}

	return fallback
}

// getSLIExchangeAverageDeviation computes the exchanges per minute (TPM) of the last sampling interval and compares it
// with the previous running average (EMA). The result is always expressed per minute, whatever the polling interval is.
// The previous value is kept when the counters cannot be compared (negative delta after a Pod restart, invalid interval).
func getSLIExchangeAverageDeviation(
	app, target v1alpha1.RuntimeInfo,
	prev *v1alpha1.SLIExchangeAverageDeviation,
	samplingInterval *time.Duration,
	sliErrPerc, sliWarnPerc int,
) *v1alpha1.SLIExchangeAverageDeviation {
	if samplingInterval == nil || *samplingInterval <= 0 {
		return prev.DeepCopy()
	}

	totalLastInterval := target.Exchange.Total - app.Exchange.Total
	if totalLastInterval < 0 {
		// Pod restart or scale down reset the cumulative counter; preserve previous baseline.
		return prev.DeepCopy()
	}

	currentTPM := float64(totalLastInterval) / samplingInterval.Minutes()

	var (
		prevAverageTPM float64
		prevSamples    int
	)

	if prev != nil && prev.SamplesCount > 0 {
		parsedAvg, err := strconv.ParseFloat(prev.AverageTPM, 64)
		if err == nil {
			prevAverageTPM = parsedAvg
			prevSamples = prev.SamplesCount
		}
	}

	newAverageTPM := currentTPM

	if prevSamples > 0 {
		newAverageTPM = sliDeviationEMAAlpha*currentTPM + (1-sliDeviationEMAAlpha)*prevAverageTPM
	}

	samplesCount := prevSamples + 1
	intervalCopy := *samplingInterval

	result := v1alpha1.SLIExchangeAverageDeviation{
		CurrentTPM:               strconv.FormatFloat(currentTPM, 'f', 2, 64),
		AverageTPM:               strconv.FormatFloat(newAverageTPM, 'f', 2, 64),
		SamplesCount:             samplesCount,
		SamplingIntervalDuration: &intervalCopy,
	}

	if prevSamples > 0 && prevAverageTPM > 0 {
		deviation := ((currentTPM - prevAverageTPM) / prevAverageTPM) * 100
		absDeviation := math.Abs(deviation)
		result.DeviationPercentage = strconv.FormatFloat(deviation, 'f', 2, 64)

		if samplesCount >= sliDeviationMinWarmupSamples {
			switch {
			case absDeviation > float64(sliErrPerc):
				result.Status = v1alpha1.SLIExchangeAverageDeviationStatusError
			case absDeviation > float64(sliWarnPerc):
				result.Status = v1alpha1.SLIExchangeAverageDeviationStatusWarning
			default:
				result.Status = v1alpha1.SLIExchangeAverageDeviationStatusSuccess
			}
		}
	}

	if target.Exchange.LastTimestamp != nil {
		result.LastTimestamp = target.Exchange.LastTimestamp
	}

	return &result
}
