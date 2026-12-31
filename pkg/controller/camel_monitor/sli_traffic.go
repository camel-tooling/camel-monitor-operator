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
	"fmt"
	"math"
	"strconv"

	"github.com/camel-tooling/camel-monitor-operator/pkg/apis/camel/v1alpha1"
	"github.com/camel-tooling/camel-monitor-operator/pkg/platform"
	"github.com/camel-tooling/camel-monitor-operator/pkg/util/log"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type podExchangeDelta struct {
	name  string
	delta int
}

// setTrafficBalancedCondition evaluates whether exchange traffic is balanced across the active Pods
// using per-Pod interval deltas and updates the TrafficBalanced condition on targetApp.
func setTrafficBalancedCondition(prevPods, currentPods []v1alpha1.PodInfo, targetApp *v1alpha1.CamelMonitor) {
	activePods := filterPodsWithExchanges(currentPods)
	if len(activePods) == 0 {
		targetApp.Status.RemoveCondition(v1alpha1.ConditionTypeTrafficBalanced)

		return
	}

	if len(activePods) == 1 {
		targetApp.Status.AddCondition(metav1.Condition{
			Type:    v1alpha1.ConditionTypeTrafficBalanced,
			Status:  metav1.ConditionTrue,
			Reason:  "SingleReplica",
			Message: "Single replica active",
		})

		return
	}

	deltas := computePodExchangeDeltas(prevPods, activePods)
	if len(deltas) < 2 {
		targetApp.Status.AddCondition(metav1.Condition{
			Type:    v1alpha1.ConditionTypeTrafficBalanced,
			Status:  metav1.ConditionUnknown,
			Reason:  "InsufficientData",
			Message: "Waiting for next polling cycle to compare traffic across replicas",
		})

		return
	}

	maxDeviationPerc := getSLITrafficBalanceMaxDeviationThreshold(targetApp)
	cond := evaluateTrafficBalanceCondition(deltas, maxDeviationPerc)
	targetApp.Status.AddCondition(cond)
}

func filterPodsWithExchanges(pods []v1alpha1.PodInfo) []v1alpha1.PodInfo {
	active := make([]v1alpha1.PodInfo, 0, len(pods))

	for _, pod := range pods {
		if pod.Runtime != nil && pod.Runtime.Exchange != nil {
			active = append(active, pod)
		}
	}

	return active
}

func computePodExchangeDeltas(prevPods, activePods []v1alpha1.PodInfo) []podExchangeDelta {
	prevTotals := make(map[string]int, len(prevPods))

	for _, pod := range prevPods {
		if pod.Runtime != nil && pod.Runtime.Exchange != nil {
			prevTotals[pod.Name] = pod.Runtime.Exchange.Total
		}
	}

	deltas := make([]podExchangeDelta, 0, len(activePods))

	for _, pod := range activePods {
		prevTotal, ok := prevTotals[pod.Name]
		if !ok {
			continue
		}

		delta := pod.Runtime.Exchange.Total - prevTotal
		if delta < 0 {
			// Counter reset after a Pod restart; skip this Pod for this cycle.
			continue
		}

		deltas = append(deltas, podExchangeDelta{
			name:  pod.Name,
			delta: delta,
		})
	}

	return deltas
}

func evaluateTrafficBalanceCondition(deltas []podExchangeDelta, maxDeviationPerc int) metav1.Condition {
	totalDelta := 0

	for _, d := range deltas {
		totalDelta += d.delta
	}

	if totalDelta == 0 {
		return metav1.Condition{
			Type:    v1alpha1.ConditionTypeTrafficBalanced,
			Status:  metav1.ConditionTrue,
			Reason:  "NoTraffic",
			Message: "No exchanges processed during the last interval",
		}
	}

	mean := float64(totalDelta) / float64(len(deltas))
	maxDeviation := -1.0
	skewedPod := deltas[0]

	for _, d := range deltas {
		deviation := math.Abs(float64(d.delta)-mean) / mean * 100
		if deviation > maxDeviation {
			maxDeviation = deviation
			skewedPod = d
		}
	}

	if maxDeviation > float64(maxDeviationPerc) {
		return metav1.Condition{
			Type:   v1alpha1.ConditionTypeTrafficBalanced,
			Status: metav1.ConditionFalse,
			Reason: "TrafficUnbalanced",
			Message: fmt.Sprintf(
				"Pod %s handled %d/%d exchanges (%.2f%% deviation from mean %.2f across %d pods, threshold %d%%)",
				skewedPod.name, skewedPod.delta, totalDelta, maxDeviation, mean, len(deltas), maxDeviationPerc,
			),
		}
	}

	return metav1.Condition{
		Type:   v1alpha1.ConditionTypeTrafficBalanced,
		Status: metav1.ConditionTrue,
		Reason: "TrafficBalanced",
		Message: fmt.Sprintf(
			"Traffic balanced across %d pods (max deviation %.2f%%, threshold %d%%)",
			len(deltas), maxDeviation, maxDeviationPerc,
		),
	}
}

func getSLITrafficBalanceMaxDeviationThreshold(target *v1alpha1.CamelMonitor) int {
	defaultValue := platform.GetSLITrafficBalanceMaxDeviationThreshold()
	if target.Annotations == nil || target.Annotations[v1alpha1.MonitorSLITrafficBalanceMaxDeviationPercentageAnnotation] == "" {
		return defaultValue
	}

	val, err := strconv.Atoi(target.Annotations[v1alpha1.MonitorSLITrafficBalanceMaxDeviationPercentageAnnotation])
	if err == nil && val >= 0 {
		return val
	}

	log.Error(err, "could not properly parse SLI traffic balance max deviation percentage (must be >= 0), fallback to default operator value")

	return defaultValue
}
