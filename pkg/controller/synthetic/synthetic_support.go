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

package synthetic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	v1alpha1 "github.com/camel-tooling/camel-monitor-operator/pkg/apis/camel/v1alpha1"
	"github.com/camel-tooling/camel-monitor-operator/pkg/client"
	"github.com/camel-tooling/camel-monitor-operator/pkg/platform"
	"github.com/camel-tooling/camel-monitor-operator/pkg/util/kubernetes"
	"github.com/camel-tooling/camel-monitor-operator/pkg/util/log"
	dto "github.com/prometheus/client_model/go"
	"github.com/prometheus/common/expfmt"
	"github.com/prometheus/common/model"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime/pkg/client"
)

// pressureThresholdPercentage is the usage percentage at or above which a Pod is considered under resource pressure.
const pressureThresholdPercentage = 90

// appObservabilityConf represents the configuration used to scrape the observability services available.
// Important: even though we allow multiple ports and endpoints (to retry when configuration is not clear), it is
// highly advisable, for performance reasons to stick to a single port and endpoint.
type appObservabilityConf struct {
	HealthPorts      []string
	MetricsPorts     []string
	MetricsEndpoints []string
	HealthEndpoints  []string
	logger           log.Logger
}

// getPods returns the pods backing the Camel application. You can provide an inspect flag to scrape health and metrics.
// The ready Pods are scraped concurrently, so that the time spent is not proportional to the number of replicas. The
// number of Pods scraped at the same time is limited (see platform.GetMaxConcurrentPodInspections). The returned Pods
// keep the order of the Pod list.
func getPods(httpClient http.Client, ctx context.Context, c client.Client, namespace string,
	matchLabelsSelector map[string]string, obsConf appObservabilityConf, inspect bool, cpuLimit *string) ([]v1alpha1.PodInfo, error) {
	var podsInfo []v1alpha1.PodInfo

	pods := &corev1.PodList{}

	err := c.List(ctx, pods,
		ctrl.InNamespace(namespace),
		ctrl.MatchingLabels(matchLabelsSelector),
	)
	if err != nil {
		return nil, err
	}

	// Callers rely on nil to tell there is no Pod at all.
	if len(pods.Items) == 0 {
		return nil, nil
	}

	var (
		wg        sync.WaitGroup
		semaphore = make(chan struct{}, platform.GetMaxConcurrentPodInspections())
	)

	// Every inspection writes only its own element, which is allocated up front: the slice is never resized.
	podsInfo = make([]v1alpha1.PodInfo, len(pods.Items))

	for i := range pods.Items {
		pod := &pods.Items[i]
		readyCondition := kubernetes.GetPodCondition(*pod, corev1.PodReady)
		isPodReady := readyCondition != nil && readyCondition.Status == corev1.ConditionTrue
		podIp := pod.Status.PodIP

		podInfo := v1alpha1.PodInfo{
			Name:           pod.GetName(),
			Status:         string(pod.Status.Phase),
			Ready:          isPodReady,
			InternalIP:     podIp,
			JolokiaEnabled: kubernetes.JolokiaEnabled(*pod),
		}
		if readyCondition != nil {
			podInfo.UptimeTimestamp = &metav1.Time{Time: readyCondition.LastTransitionTime.Time}
		}

		podsInfo[i] = podInfo

		if isPodReady && inspect {
			semaphore <- struct{}{}

			wg.Go(func() {
				defer func() { <-semaphore }()

				inspectPod(ctx, httpClient, pod, &podsInfo[i], podIp, obsConf, cpuLimit)
			})
		}
	}

	wg.Wait()

	return podsInfo, nil
}

// inspectPod scan a ready Pod and scrape health and metrics which it stores on podInfo resource.
func inspectPod(ctx context.Context, httpClient http.Client, pod *corev1.Pod, podInfo *v1alpha1.PodInfo, podIp string,
	obsConf appObservabilityConf, cpuLimit *string) {
	podInfo.ObservabilityService = &v1alpha1.ObservabilityServiceInfo{}

	err := setHealth(ctx, httpClient, podInfo, podIp, obsConf)
	if err != nil {
		reason := "Could not scrape health endpoint: " + err.Error()
		obsConf.logger.Infof("Pod %s/%s: %s", pod.GetNamespace(), pod.GetName(), reason)
		podInfo.Reason = reason
	}

	err = setMetrics(ctx, httpClient, podInfo, podIp, obsConf)
	if err != nil {
		reason := "Could not scrape metrics endpoint: " + err.Error()
		obsConf.logger.Infof("Pod %s/%s: %s", pod.GetNamespace(), pod.GetName(), reason)

		if podInfo.Reason != "" {
			podInfo.Reason += ". "
		}

		podInfo.Reason += reason
	}

	err = setCPUPressure(podInfo, cpuLimit)
	if err != nil {
		obsConf.logger.Error(err, "Could not parse cpu usage/max value, skipping")
	}
}

//nolint:nestif
func setCPUPressure(podInfo *v1alpha1.PodInfo, cpuLimit *string) error {
	if cpuLimit != nil && *cpuLimit != "" {
		podInfo.ProcessCPUMax = cpuLimit
		// At this stage we should have already the cpu usage metric collected (if it exists)
		// therefore we can calculate the cpu pressure flag
		if podInfo.ProcessCPUUsed != nil {
			val, err1 := strconv.ParseFloat(*podInfo.ProcessCPUUsed, 64)
			if err1 != nil {
				return err1
			}

			cpuMax, err2 := strconv.ParseFloat(*podInfo.ProcessCPUMax, 64)
			if err2 != nil {
				return err2
			}

			cpuPerc := val / cpuMax * 100
			if cpuPerc >= pressureThresholdPercentage {
				podInfo.HasCPUPressure = true
			}
		}
	}

	return nil
}

// GetAppObservabilityConf is in charge to return the configuration required to scrape application observability
// endpoints. It tries to return any existing proving endpoints (stored in status), otherwise it returns a new
// configuration based on conventional values.
func GetAppObservabilityConf(cmon *v1alpha1.CamelMonitor) appObservabilityConf {
	existingHealthPort := ""
	existingMetricsPort := ""
	existingMetricsEndpoint := ""
	existingHealthEndpoint := ""

	if len(cmon.Status.Pods) > 0 && cmon.Status.Pods[0].ObservabilityService != nil {
		// we try to reuse any existing previous proven working configuration
		existingHealthPort = cmon.Status.Pods[0].ObservabilityService.HealthPort
		existingMetricsPort = cmon.Status.Pods[0].ObservabilityService.MetricsPort
		existingMetricsEndpoint = cmon.Status.Pods[0].ObservabilityService.MetricsEndpoint
		existingHealthEndpoint = cmon.Status.Pods[0].ObservabilityService.HealthEndpoint
	}

	obsConf := appObservabilityConf{
		HealthPorts:      getObservabilityHealthPorts(cmon.GetAnnotations(), existingHealthPort),
		MetricsPorts:     getObservabilityMetricsPorts(cmon.GetAnnotations(), existingMetricsPort),
		MetricsEndpoints: getObservabilityMetricsEndpoint(cmon.GetAnnotations(), existingMetricsEndpoint),
		HealthEndpoints:  getObservabilityHealthEndpoints(cmon.GetAnnotations(), existingHealthEndpoint),
		logger: log.Log.WithValues("request-namespace", cmon.Namespace, "request-name", cmon.Name).
			ForCamelMonitor(cmon),
	}

	return obsConf
}

func getObservabilityHealthPorts(appAnnotations map[string]string, existingPort string) []string {
	if appAnnotations != nil && appAnnotations[v1alpha1.MonitorObservabilityServicesHealthPorts] != "" {
		return strings.Split(appAnnotations[v1alpha1.MonitorObservabilityServicesHealthPorts], ",")
	}

	isDefault, defaultEndpoint := platform.GetObservabilityHealthPorts()
	if isDefault && existingPort != "" {
		return []string{existingPort}
	}

	return defaultEndpoint
}

func getObservabilityMetricsPorts(appAnnotations map[string]string, existingPort string) []string {
	if appAnnotations != nil && appAnnotations[v1alpha1.MonitorObservabilityServicesMetricsPorts] != "" {
		return strings.Split(appAnnotations[v1alpha1.MonitorObservabilityServicesMetricsPorts], ",")
	}

	isDefault, defaultEndpoint := platform.GetObservabilityMetricsPorts()
	if isDefault && existingPort != "" {
		return []string{existingPort}
	}

	return defaultEndpoint
}

func getObservabilityMetricsEndpoint(appAnnotations map[string]string, existingEndpoint string) []string {
	if appAnnotations != nil && appAnnotations[v1alpha1.MonitorObservabilityServicesMetricsEndpoint] != "" {
		return strings.Split(appAnnotations[v1alpha1.MonitorObservabilityServicesMetricsEndpoint], ",")
	}

	isDefault, defaultEndpoint := platform.GetObservabilityMetricsEndpoints()
	if isDefault && existingEndpoint != "" {
		return []string{existingEndpoint}
	}

	return defaultEndpoint
}

func getObservabilityHealthEndpoints(appAnnotations map[string]string, existingEndpoint string) []string {
	if appAnnotations != nil && appAnnotations[v1alpha1.MonitorObservabilityServicesHealthEndpoint] != "" {
		return strings.Split(appAnnotations[v1alpha1.MonitorObservabilityServicesHealthEndpoint], ",")
	}

	isDefault, defaultEndpoint := platform.GetObservabilityHealthEndpoints()
	if isDefault && existingEndpoint != "" {
		return []string{existingEndpoint}
	}

	return defaultEndpoint
}

func setMetrics(ctx context.Context, httpClient http.Client, podInfo *v1alpha1.PodInfo,
	podIp string, obsConf appObservabilityConf) error {
	for _, port := range obsConf.MetricsPorts {
		hostPort := net.JoinHostPort(podIp, port)

		for _, endpoint := range obsConf.MetricsEndpoints {
			found, portWorks, err := collectMetrics(ctx, httpClient, podInfo, hostPort, port, endpoint, obsConf)
			if err != nil {
				return err
			}

			if !portWorks {
				// no reason to continue checking alternative endpoints,
				// this port is not responding
				break
			}

			if found {
				return nil
			}
		}
	}

	return errors.New("no valid metrics endpoint found")
}

// will return endpoint success, port success, error.
func collectMetrics(ctx context.Context, httpClient http.Client, podInfo *v1alpha1.PodInfo,
	hostPort string, port string, endpoint string, obsConf appObservabilityConf) (bool, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://%s/%s", hostPort, endpoint), nil)
	if err != nil {
		return false, false, err
	}

	// Quarkus runtime specific, see https://github.com/apache/camel-quarkus/issues/7405
	req.Header.Add("Accept", "text/plain, */*")

	resp, err := httpClient.Do(req)
	if err != nil {
		// We don't return an error on purpose: the caller will try
		// the next port.
		obsConf.logger.Infof("cannot connect to %s. Trying on another port if available", hostPort)

		// Tell the caller to stop trying endpoints for this port.
		return false, false, nil
	}
	defer func() {
		err := resp.Body.Close()
		if err != nil {
			obsConf.logger.Error(err, "failed to close response body")
		}
	}()

	if resp.StatusCode == http.StatusNotFound {
		// Retry possible alternative endpoints.
		obsConf.logger.Infof("%s not found. Trying on another endpoint if available", endpoint)

		return false, true, nil
	}

	if resp.StatusCode != http.StatusOK {
		return false, true, fmt.Errorf("HTTP status not OK, it was %d", resp.StatusCode)
	}

	metrics, err := parseMetrics(resp.Body)
	if err != nil {
		return false, true, err
	}

	podInfo.ObservabilityService.MetricsEndpoint = endpoint
	podInfo.ObservabilityService.MetricsPort = port

	if podInfo.Runtime == nil {
		podInfo.Runtime = &v1alpha1.RuntimeInfo{}
	}

	if podInfo.Runtime.Exchange == nil {
		podInfo.Runtime.Exchange = &v1alpha1.ExchangeInfo{}
	}

	if metric, ok := metrics[v1alpha1.Metric_app_info]; ok {
		populateRuntimeInfo(metric, v1alpha1.Metric_app_info, podInfo, obsConf)
	}

	podInfo.Runtime.Exchange.Total = int(ptr.Deref(
		getCounter(metrics, v1alpha1.Metric_camel_exchanges_total, obsConf),
		0,
	))
	podInfo.Runtime.Exchange.Failed = int(ptr.Deref(
		getCounter(metrics, v1alpha1.Metric_camel_exchanges_failed_total, obsConf),
		0,
	))
	podInfo.Runtime.Exchange.Succeeded = int(ptr.Deref(
		getCounter(metrics, v1alpha1.Metric_camel_exchanges_succeeded_total, obsConf),
		0,
	))
	// Note: camel is reporting this as a gauge
	podInfo.Runtime.Exchange.Pending = int(ptr.Deref(
		getGauge(metrics, v1alpha1.Metric_camel_exchanges_inflight, obsConf),
		0,
	))

	exchangeLastTimestamp := getGauge(
		metrics,
		v1alpha1.Metric_camel_exchanges_last_timestamp,
		obsConf,
	)
	if exchangeLastTimestamp != nil {
		timeUnixMilli := time.UnixMilli(int64(math.Round(*exchangeLastTimestamp)))
		podInfo.Runtime.Exchange.LastTimestamp = &metav1.Time{Time: timeUnixMilli}
	}

	processFloatVal := getGauge(metrics, v1alpha1.Metric_system_cpu_usage, obsConf)
	if processFloatVal != nil {
		// Values are expressed in cores in Prometheus, whilst we want millicores.
		podInfo.ProcessCPUUsed = new(
			strconv.FormatFloat(*processFloatVal*1000, 'f', 0, 64),
		)
	}

	podInfo.JVMMemoryUsed = new(int64(
		*getGaugeWithLabel(metrics, v1alpha1.Metric_jvm_memory_used, "area", "heap", obsConf),
	))

	podInfo.JVMMemoryMax = new(int64(
		*getGaugeWithLabel(metrics, v1alpha1.Metric_jvm_memory_max, "area", "heap", obsConf),
	))

	if podInfo.JVMMemoryUsed != nil &&
		podInfo.JVMMemoryMax != nil &&
		*podInfo.JVMMemoryMax > 0 {
		memoryPercentage := float64(*podInfo.JVMMemoryUsed) /
			float64(*podInfo.JVMMemoryMax) * 100

		if memoryPercentage >= pressureThresholdPercentage {
			podInfo.HasMemoryPressure = true
		}
	}

	setFilePressure(metrics, podInfo, obsConf)

	return true, true, nil
}

func setFilePressure(metrics map[string]*dto.MetricFamily, podInfo *v1alpha1.PodInfo, obsConf appObservabilityConf) {
	if _, ok := metrics[v1alpha1.Metric_process_files_open]; ok {
		filesOpen := getGauge(metrics, v1alpha1.Metric_process_files_open, obsConf)
		if filesOpen != nil {
			podInfo.ProcessFilesOpen = new(int64(*filesOpen))
		}
	}

	if _, ok := metrics[v1alpha1.Metric_process_files_max]; ok {
		filesMax := getGauge(metrics, v1alpha1.Metric_process_files_max, obsConf)
		if filesMax != nil {
			podInfo.ProcessFilesMax = new(int64(*filesMax))
		}
	}

	if podInfo.ProcessFilesOpen != nil && podInfo.ProcessFilesMax != nil && *podInfo.ProcessFilesMax > 0 {
		filePercentage := float64(*podInfo.ProcessFilesOpen) / float64(*podInfo.ProcessFilesMax) * 100
		if filePercentage >= pressureThresholdPercentage {
			podInfo.HasFilePressure = true
		}
	}
}

func parseMetrics(reader io.Reader) (map[string]*dto.MetricFamily, error) {
	parser := expfmt.NewTextParser(model.UTF8Validation)

	mf, err := parser.TextToMetricFamilies(reader)
	if err != nil {
		return nil, err
	}

	return mf, nil
}

func populateRuntimeInfo(metric *dto.MetricFamily, metricName string, podInfo *v1alpha1.PodInfo, obsConf appObservabilityConf) {
	if len(metric.GetMetric()) != 1 {
		obsConf.logger.Infof("WARN: expected exactly one %s metric, got %d", metricName, len(metric.GetMetric()))

		return
	}

	for _, label := range metric.GetMetric()[0].GetLabel() {
		switch ptr.Deref(label.Name, "") {
		case "camel_runtime_provider":
			podInfo.Runtime.RuntimeProvider = ptr.Deref(label.Value, "")
		case "camel_runtime_version":
			podInfo.Runtime.RuntimeVersion = ptr.Deref(label.Value, "")
		case "camel_version":
			podInfo.Runtime.CamelVersion = ptr.Deref(label.Value, "")
		}
	}
}

func getCounter(metrics map[string]*dto.MetricFamily, metricName string, obsConf appObservabilityConf) *float64 {
	if metric, ok := metrics[metricName]; ok {
		if len(metric.GetMetric()) == 0 {
			obsConf.logger.Debugf("expected at least 1 %s metric, got %d", metricName, len(metric.GetMetric()))

			return nil
		}

		if metric.GetMetric()[0].GetCounter() == nil {
			obsConf.logger.Debugf("expected %s metric to be a counter", metricName)

			return nil
		}

		return metric.GetMetric()[0].GetCounter().Value
	}

	return nil
}

func getGauge(metrics map[string]*dto.MetricFamily, metricName string, obsConf appObservabilityConf) *float64 {
	return getGaugeInternal(metrics, metricName, "", "", obsConf)
}

// getGaugeWithLabel filter the gauge with the label provided.
func getGaugeWithLabel(metrics map[string]*dto.MetricFamily, metricName, labelName, labelValue string, obsConf appObservabilityConf) *float64 {
	return getGaugeInternal(metrics, metricName, labelName, labelValue, obsConf)
}

func getGaugeInternal(metrics map[string]*dto.MetricFamily, metricName, labelName, labelValue string, obsConf appObservabilityConf) *float64 {
	var total float64

	if metric, ok := metrics[metricName]; ok {
		if len(metric.GetMetric()) == 0 {
			obsConf.logger.Debugf("expected at least 1 %s metric, got %d", metricName, len(metric.GetMetric()))

			return nil
		}

		for _, g := range metric.GetMetric() {
			if g.GetGauge() != nil && accept(g.GetLabel(), labelName, labelValue) {
				total += g.GetGauge().GetValue()
			}
		}
	}

	return &total
}

// accept filters the labels and return true if there is no filter (labelName=="") or it
// matches any label provided.
func accept(labelPair []*dto.LabelPair, labelName, labelValue string) bool {
	if labelName == "" {
		return true
	}

	for _, lp := range labelPair {
		if lp.GetName() == labelName && lp.GetValue() == labelValue {
			return true
		}
	}

	return false
}

func setHealth(ctx context.Context, httpClient http.Client, podInfo *v1alpha1.PodInfo,
	podIp string, obsConf appObservabilityConf) error {
	for _, port := range obsConf.HealthPorts {
		hostPort := net.JoinHostPort(podIp, port)

		for _, he := range obsConf.HealthEndpoints {
			found, portWorks, err := checkHealthEndpoint(ctx, httpClient, podInfo, hostPort, port, he, obsConf)
			if err != nil {
				return err
			}

			if !portWorks {
				// no reason to continue checking alternative endpoints,
				// this port is not responding
				break
			}

			if found {
				return nil
			}
		}
	}

	return errors.New("no valid health endpoint found")
}

// will return endpoint success, port success, error.
func checkHealthEndpoint(ctx context.Context, httpClient http.Client, podInfo *v1alpha1.PodInfo,
	hostPort string, port string, healthEndpoint string, obsConf appObservabilityConf) (bool, bool, error) {
	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		fmt.Sprintf("http://%s/%s", hostPort, healthEndpoint),
		nil,
	)
	if err != nil {
		return false, false, err
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		// We don't return an error on purpose: the caller will try
		// the next port.
		obsConf.logger.Infof("cannot connect to %s. Trying on another port if available", hostPort)

		return false, false, nil
	}
	defer func() {
		err := resp.Body.Close()
		if err != nil {
			obsConf.logger.Error(err, "failed to close response body")
		}
	}()

	status := resp.Status

	if resp.StatusCode == http.StatusNotFound {
		// Retry possible alternative endpoints.
		obsConf.logger.Infof("%s not found. Trying on another endpoint if available", healthEndpoint)

		return false, true, nil
	}

	// The endpoint reports 503 when the service is down, but still
	// provides the health information.
	if resp.StatusCode == http.StatusOK ||
		resp.StatusCode == http.StatusServiceUnavailable {
		podInfo.ObservabilityService.HealthPort = port
		podInfo.ObservabilityService.HealthEndpoint = healthEndpoint

		status, err = parseHealthStatus(resp.Body)
		if err != nil {
			return false, true, err
		}
	}

	if podInfo.Runtime == nil {
		podInfo.Runtime = &v1alpha1.RuntimeInfo{
			Status: status,
		}
	}

	// We found a working endpoint.
	return true, true, nil
}

func parseHealthStatus(reader io.Reader) (string, error) {
	var healthContent map[string]any

	err := json.NewDecoder(reader).Decode(&healthContent)
	if err != nil {
		return "", err
	}

	status, ok := healthContent["status"].(string)
	if !ok {
		return "", errors.New("health endpoint syntax error: missing .status property")
	}

	return status, nil
}

func setMonitoringCondition(app, targetApp *v1alpha1.CamelMonitor, pods []v1alpha1.PodInfo) {
	if targetApp.Status.Phase == v1alpha1.CamelMonitorPhasePaused || len(pods) == 0 {
		targetApp.Status.AddCondition(metav1.Condition{
			Type:    v1alpha1.ConditionTypeMetricsAvailable,
			Status:  metav1.ConditionUnknown,
			Reason:  "MonitoringComplete",
			Message: "No active Pod available",
		})
		targetApp.Status.AddCondition(metav1.Condition{
			Type:    v1alpha1.ConditionTypeHealthy,
			Status:  metav1.ConditionUnknown,
			Reason:  "HealthCheckCompleted",
			Message: "No active Pod available",
		})
		// These are calculated from the Pods
		targetApp.Status.RemoveCondition(
			v1alpha1.ConditionTypeMemoryPressure,
			v1alpha1.ConditionTypeCPUPressure,
			v1alpha1.ConditionTypeFilePressure,
		)
		targetApp.Status.SetPressureCondition()

		return
	}

	monitoredMessage := "Some Pod is not ready. See specific Pods status messages"
	monitoredReason := "MonitoringComplete"
	monitoredCondition := metav1.ConditionFalse

	if allPodsReady(pods) {
		monitoredCondition, monitoredReason, monitoredMessage = getReadyPodsMonitoringCondition(app, pods)
	}

	targetApp.Status.AddCondition(metav1.Condition{
		Type:    v1alpha1.ConditionTypeMetricsAvailable,
		Status:  monitoredCondition,
		Reason:  monitoredReason,
		Message: monitoredMessage,
	})

	healthMessage := "Some Pod is not ready. See specific Pods status messages"
	healthCondition := metav1.ConditionFalse

	if allPodsUp(pods) {
		healthCondition = metav1.ConditionTrue
		healthMessage = "All Pods are reported as healthy"
	} else if allPodsReady(pods) {
		healthMessage = "Could not verify health status. See specific Pods status messages"
	}

	targetApp.Status.AddCondition(metav1.Condition{
		Type:    v1alpha1.ConditionTypeHealthy,
		Status:  healthCondition,
		Reason:  "HealthCheckCompleted",
		Message: healthMessage,
	})

	memoryPressureCondition := metav1.ConditionFalse
	memoryPressureMessage := "No JVM memory pressure detected"

	if podMemoryPressure(pods) {
		memoryPressureCondition = metav1.ConditionTrue
		memoryPressureMessage = "At least one Pod has JVM memory pressure"
	}

	targetApp.Status.AddCondition(metav1.Condition{
		Type:    v1alpha1.ConditionTypeMemoryPressure,
		Status:  memoryPressureCondition,
		Reason:  "JVMMemoryPressure",
		Message: memoryPressureMessage,
	})

	cpuPressureCondition := metav1.ConditionFalse
	cpuPressureMessage := "No CPU pressure detected"

	if podCpuPressure(pods) {
		cpuPressureCondition = metav1.ConditionTrue
		cpuPressureMessage = "At least one Pod has CPU pressure"
	}

	targetApp.Status.AddCondition(metav1.Condition{
		Type:    v1alpha1.ConditionTypeCPUPressure,
		Status:  cpuPressureCondition,
		Reason:  "CPUPressure",
		Message: cpuPressureMessage,
	})

	// The file descriptor metrics may not be exposed by the application (ie, Camel Main
	// before 4.24.0), in which case we don't want to report a misleading "no pressure".
	if podFilePressureAvailable(pods) {
		filePressureCondition := metav1.ConditionFalse
		filePressureMessage := "No file descriptor pressure detected"

		if podFilePressure(pods) {
			filePressureCondition = metav1.ConditionTrue
			filePressureMessage = "At least one Pod has file descriptor pressure"
		}

		targetApp.Status.AddCondition(metav1.Condition{
			Type:    v1alpha1.ConditionTypeFilePressure,
			Status:  filePressureCondition,
			Reason:  "FilePressure",
			Message: filePressureMessage,
		})
	} else {
		targetApp.Status.RemoveCondition(v1alpha1.ConditionTypeFilePressure)
	}

	targetApp.Status.SetPressureCondition()
}

func podMemoryPressure(pods []v1alpha1.PodInfo) bool {
	for _, pod := range pods {
		if pod.HasMemoryPressure {
			return true
		}
	}

	return false
}

func podCpuPressure(pods []v1alpha1.PodInfo) bool {
	for _, pod := range pods {
		if pod.HasCPUPressure {
			return true
		}
	}

	return false
}

func podFilePressure(pods []v1alpha1.PodInfo) bool {
	for _, pod := range pods {
		if pod.HasFilePressure {
			return true
		}
	}

	return false
}

// podFilePressureAvailable returns true if at least one Pod exposes the file descriptor metrics.
func podFilePressureAvailable(pods []v1alpha1.PodInfo) bool {
	for _, pod := range pods {
		if pod.ProcessFilesOpen != nil && pod.ProcessFilesMax != nil {
			return true
		}
	}

	return false
}

func allPodsReady(pods []v1alpha1.PodInfo) bool {
	for _, pod := range pods {
		if !pod.Ready {
			return false
		}
	}

	return true
}

func countPodsWithStatus(pods []v1alpha1.PodInfo, status string) int {
	podsCount := 0

	for _, pod := range pods {
		if status == pod.Status {
			podsCount++
		}
	}

	return podsCount
}

func allPodsUp(pods []v1alpha1.PodInfo) bool {
	for _, pod := range pods {
		if pod.Runtime == nil || pod.Runtime.Status != v1alpha1.PodStatusUP {
			return false
		}
	}

	return true
}

func getReadyPodsMonitoringCondition(app *v1alpha1.CamelMonitor, pods []v1alpha1.PodInfo) (metav1.ConditionStatus, string, string) {
	if anyPodScrapeFailed(pods) {
		return metav1.ConditionFalse, "MonitoringError", "Could not scrape health or metrics endpoints. See specific Pods status messages"
	}

	monitoredMessage := "Success"
	if app.Status.Replicas != nil && len(pods) != int(*app.Status.Replicas) {
		monitoredMessage = fmt.Sprintf("%d out of %d pods available", len(pods), int(*app.Status.Replicas))
	}

	return metav1.ConditionTrue, "MonitoringComplete", monitoredMessage
}

func anyPodScrapeFailed(pods []v1alpha1.PodInfo) bool {
	for _, pod := range pods {
		if pod.Reason != "" {
			return true
		}
	}

	return false
}
