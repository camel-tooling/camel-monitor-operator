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
	"math"
	"strconv"
	"time"

	"github.com/camel-tooling/camel-monitor-operator/pkg/apis/camel/v1alpha1"
	"github.com/camel-tooling/camel-monitor-operator/pkg/platform"
	"github.com/camel-tooling/camel-monitor-operator/pkg/util/log"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type sliDeviationConfig struct {
	errPerc          int
	warnPerc         int
	emaAlpha         float64
	minWarmupSamples int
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
	cfg sliDeviationConfig,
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
		newAverageTPM = cfg.emaAlpha*currentTPM + (1-cfg.emaAlpha)*prevAverageTPM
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

		if samplesCount >= cfg.minWarmupSamples {
			switch {
			case absDeviation > float64(cfg.errPerc):
				result.Status = v1alpha1.SLIExchangeAverageDeviationStatusError
			case absDeviation > float64(cfg.warnPerc):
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

func getSLIExchangeErrorThreshold(target *v1alpha1.CamelMonitor) int {
	defaultValue := platform.GetSLIExchangeErrorThreshold()
	if target.Annotations == nil || target.Annotations[v1alpha1.MonitorSLIExchangeErrorPercentageAnnotation] == "" {
		return defaultValue
	}

	val, err := strconv.Atoi(target.Annotations[v1alpha1.MonitorSLIExchangeErrorPercentageAnnotation])
	if err == nil {
		return val
	}

	log.Error(err, "could not properly parse SLI error percentage, fallback to default operator value")

	return defaultValue
}

func getSLIExchangeWarningThreshold(target *v1alpha1.CamelMonitor) int {
	defaultValue := platform.GetSLIExchangeWarningThreshold()
	if target.Annotations == nil || target.Annotations[v1alpha1.MonitorSLIExchangeWarningPercentageAnnotation] == "" {
		return defaultValue
	}

	val, err := strconv.Atoi(target.Annotations[v1alpha1.MonitorSLIExchangeWarningPercentageAnnotation])
	if err == nil {
		return val
	}

	log.Error(err, "could not properly parse SLI warning percentage, fallback to default operator value")

	return defaultValue
}

func getSLIExchangeDeviationErrorThreshold(target *v1alpha1.CamelMonitor) int {
	defaultValue := platform.GetSLIExchangeDeviationErrorThreshold()
	if target.Annotations == nil || target.Annotations[v1alpha1.MonitorSLIExchangeDeviationErrorPercentageAnnotation] == "" {
		return defaultValue
	}

	val, err := strconv.Atoi(target.Annotations[v1alpha1.MonitorSLIExchangeDeviationErrorPercentageAnnotation])
	if err == nil {
		return val
	}

	log.Error(err, "could not properly parse SLI deviation error percentage, fallback to default operator value")

	return defaultValue
}

func getSLIExchangeDeviationWarningThreshold(target *v1alpha1.CamelMonitor) int {
	defaultValue := platform.GetSLIExchangeDeviationWarningThreshold()
	if target.Annotations == nil || target.Annotations[v1alpha1.MonitorSLIExchangeDeviationWarningPercentageAnnotation] == "" {
		return defaultValue
	}

	val, err := strconv.Atoi(target.Annotations[v1alpha1.MonitorSLIExchangeDeviationWarningPercentageAnnotation])
	if err == nil {
		return val
	}

	log.Error(err, "could not properly parse SLI deviation warning percentage, fallback to default operator value")

	return defaultValue
}

func getSLIExchangeDeviationEMAAlpha(target *v1alpha1.CamelMonitor) float64 {
	defaultValue := platform.GetSLIExchangeDeviationEMAAlpha()
	if target.Annotations == nil || target.Annotations[v1alpha1.MonitorSLIExchangeDeviationEMAAlphaAnnotation] == "" {
		return defaultValue
	}

	val, err := strconv.ParseFloat(target.Annotations[v1alpha1.MonitorSLIExchangeDeviationEMAAlphaAnnotation], 64)
	if err == nil && val > 0 && val <= 1 {
		return val
	}

	log.Error(err, "could not properly parse SLI deviation EMA alpha (must be in (0, 1]), fallback to default operator value")

	return defaultValue
}

func getSLIExchangeDeviationMinWarmupSamples(target *v1alpha1.CamelMonitor) int {
	defaultValue := platform.GetSLIExchangeDeviationMinWarmupSamples()
	if target.Annotations == nil || target.Annotations[v1alpha1.MonitorSLIExchangeDeviationMinWarmupSamplesAnnotation] == "" {
		return defaultValue
	}

	val, err := strconv.Atoi(target.Annotations[v1alpha1.MonitorSLIExchangeDeviationMinWarmupSamplesAnnotation])
	if err == nil && val >= 1 {
		return val
	}

	log.Error(err, "could not properly parse SLI deviation min warmup samples (must be >= 1), fallback to default operator value")

	return defaultValue
}
