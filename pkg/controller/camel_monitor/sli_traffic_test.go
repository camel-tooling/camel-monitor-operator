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
	"testing"

	"github.com/camel-tooling/camel-monitor-operator/pkg/apis/camel/v1alpha1"
	"github.com/camel-tooling/camel-monitor-operator/pkg/platform"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func podWithExchanges(name string, total int) v1alpha1.PodInfo {
	return v1alpha1.PodInfo{
		Name: name,
		Runtime: &v1alpha1.RuntimeInfo{
			Exchange: &v1alpha1.ExchangeInfo{
				Total: total,
			},
		},
	}
}

func TestSetTrafficBalancedCondition(t *testing.T) {
	t.Run("removes condition when no active pods with exchanges exist", func(t *testing.T) {
		target := monitorWithAnnotations(nil)
		target.Status.AddCondition(metav1.Condition{
			Type:   v1alpha1.ConditionTypeTrafficBalanced,
			Status: metav1.ConditionTrue,
			Reason: "TrafficBalanced",
		})

		setTrafficBalancedCondition(nil, nil, target)
		assert.Nil(t, target.Status.GetCondition(v1alpha1.ConditionTypeTrafficBalanced))
	})

	t.Run("removes condition for single replica", func(t *testing.T) {
		target := monitorWithAnnotations(nil)
		target.Status.AddCondition(metav1.Condition{
			Type:   v1alpha1.ConditionTypeTrafficBalanced,
			Status: metav1.ConditionTrue,
			Reason: "TrafficBalanced",
		})
		current := []v1alpha1.PodInfo{podWithExchanges("pod-1", 100)}

		setTrafficBalancedCondition(nil, current, target)
		assert.Nil(t, target.Status.GetCondition(v1alpha1.ConditionTypeTrafficBalanced))
	})

	t.Run("reports Unknown when newly scaled pod has no previous baseline yet", func(t *testing.T) {
		target := monitorWithAnnotations(nil)
		prev := []v1alpha1.PodInfo{podWithExchanges("pod-1", 1000)}
		current := []v1alpha1.PodInfo{
			podWithExchanges("pod-1", 1050),
			podWithExchanges("pod-2", 50),
		}

		setTrafficBalancedCondition(prev, current, target)

		cond := target.Status.GetCondition(v1alpha1.ConditionTypeTrafficBalanced)
		require.NotNil(t, cond)
		assert.Equal(t, metav1.ConditionUnknown, cond.Status)
		assert.Equal(t, "InsufficientData", cond.Reason)
	})

	t.Run("reports True when two replicas have balanced interval deltas despite different cumulative totals", func(t *testing.T) {
		target := monitorWithAnnotations(nil)
		prev := []v1alpha1.PodInfo{
			podWithExchanges("pod-1", 10000),
			podWithExchanges("pod-2", 100),
		}
		current := []v1alpha1.PodInfo{
			podWithExchanges("pod-1", 10055),
			podWithExchanges("pod-2", 145),
		}

		setTrafficBalancedCondition(prev, current, target)

		cond := target.Status.GetCondition(v1alpha1.ConditionTypeTrafficBalanced)
		require.NotNil(t, cond)
		assert.Equal(t, metav1.ConditionTrue, cond.Status)
		assert.Equal(t, "TrafficBalanced", cond.Reason)
	})

	t.Run("reports False when one of two replicas handles all traffic", func(t *testing.T) {
		target := monitorWithAnnotations(nil)
		prev := []v1alpha1.PodInfo{
			podWithExchanges("pod-1", 100),
			podWithExchanges("pod-2", 100),
		}
		current := []v1alpha1.PodInfo{
			podWithExchanges("pod-1", 200),
			podWithExchanges("pod-2", 100),
		}

		setTrafficBalancedCondition(prev, current, target)

		cond := target.Status.GetCondition(v1alpha1.ConditionTypeTrafficBalanced)
		require.NotNil(t, cond)
		assert.Equal(t, metav1.ConditionFalse, cond.Status)
		assert.Equal(t, "TrafficUnbalanced", cond.Reason)
		assert.Contains(t, cond.Message, "pod-1")
	})

	t.Run("reports False when one of three replicas is idle", func(t *testing.T) {
		target := monitorWithAnnotations(nil)
		prev := []v1alpha1.PodInfo{
			podWithExchanges("pod-1", 10),
			podWithExchanges("pod-2", 10),
			podWithExchanges("pod-3", 10),
		}
		current := []v1alpha1.PodInfo{
			podWithExchanges("pod-1", 70),
			podWithExchanges("pod-2", 70),
			podWithExchanges("pod-3", 10),
		}

		setTrafficBalancedCondition(prev, current, target)

		cond := target.Status.GetCondition(v1alpha1.ConditionTypeTrafficBalanced)
		require.NotNil(t, cond)
		assert.Equal(t, metav1.ConditionFalse, cond.Status)
		assert.Equal(t, "TrafficUnbalanced", cond.Reason)
		assert.Contains(t, cond.Message, "pod-3")
	})

	t.Run("reports True when no exchanges occurred in the last interval", func(t *testing.T) {
		target := monitorWithAnnotations(nil)
		prev := []v1alpha1.PodInfo{
			podWithExchanges("pod-1", 100),
			podWithExchanges("pod-2", 100),
		}
		current := []v1alpha1.PodInfo{
			podWithExchanges("pod-1", 100),
			podWithExchanges("pod-2", 100),
		}

		setTrafficBalancedCondition(prev, current, target)

		cond := target.Status.GetCondition(v1alpha1.ConditionTypeTrafficBalanced)
		require.NotNil(t, cond)
		assert.Equal(t, metav1.ConditionTrue, cond.Status)
		assert.Equal(t, "NoTraffic", cond.Reason)
	})

	t.Run("evaluates low traffic without filtering", func(t *testing.T) {
		target := monitorWithAnnotations(nil)
		prev := []v1alpha1.PodInfo{
			podWithExchanges("pod-1", 10),
			podWithExchanges("pod-2", 10),
		}
		current := []v1alpha1.PodInfo{
			podWithExchanges("pod-1", 12),
			podWithExchanges("pod-2", 10),
		}

		setTrafficBalancedCondition(prev, current, target)

		cond := target.Status.GetCondition(v1alpha1.ConditionTypeTrafficBalanced)
		require.NotNil(t, cond)
		assert.Equal(t, metav1.ConditionFalse, cond.Status)
		assert.Equal(t, "TrafficUnbalanced", cond.Reason)
	})

	t.Run("skips pod with negative delta after counter reset", func(t *testing.T) {
		target := monitorWithAnnotations(nil)
		prev := []v1alpha1.PodInfo{
			podWithExchanges("pod-1", 500),
			podWithExchanges("pod-2", 500),
		}
		current := []v1alpha1.PodInfo{
			podWithExchanges("pod-1", 550),
			podWithExchanges("pod-2", 10),
		}

		setTrafficBalancedCondition(prev, current, target)

		cond := target.Status.GetCondition(v1alpha1.ConditionTypeTrafficBalanced)
		require.NotNil(t, cond)
		assert.Equal(t, metav1.ConditionUnknown, cond.Status)
		assert.Equal(t, "InsufficientData", cond.Reason)
	})

	t.Run("respects custom max deviation threshold annotation", func(t *testing.T) {
		// 65 vs 35 -> mean 50, deviation 30% -> False with default 20%, True when threshold is 40%
		target := monitorWithAnnotations(map[string]string{
			v1alpha1.MonitorSLITrafficBalanceMaxDeviationPercentageAnnotation: "40",
		})
		prev := []v1alpha1.PodInfo{
			podWithExchanges("pod-1", 0),
			podWithExchanges("pod-2", 0),
		}
		current := []v1alpha1.PodInfo{
			podWithExchanges("pod-1", 65),
			podWithExchanges("pod-2", 35),
		}

		setTrafficBalancedCondition(prev, current, target)

		cond := target.Status.GetCondition(v1alpha1.ConditionTypeTrafficBalanced)
		require.NotNil(t, cond)
		assert.Equal(t, metav1.ConditionTrue, cond.Status)
	})
}

func TestGetSLITrafficBalanceMaxDeviationThreshold(t *testing.T) {
	t.Setenv(platform.SLITrafficBalanceMaxDeviationPercentage, "40")

	assert.Equal(t, 40, getSLITrafficBalanceMaxDeviationThreshold(monitorWithAnnotations(nil)))
	assert.Equal(t, 40, getSLITrafficBalanceMaxDeviationThreshold(monitorWithAnnotations(map[string]string{
		v1alpha1.MonitorSLITrafficBalanceMaxDeviationPercentageAnnotation: "",
	})))
	assert.Equal(t, 25, getSLITrafficBalanceMaxDeviationThreshold(monitorWithAnnotations(map[string]string{
		v1alpha1.MonitorSLITrafficBalanceMaxDeviationPercentageAnnotation: "25",
	})))
	assert.Equal(t, 0, getSLITrafficBalanceMaxDeviationThreshold(monitorWithAnnotations(map[string]string{
		v1alpha1.MonitorSLITrafficBalanceMaxDeviationPercentageAnnotation: "0",
	})))
	assert.Equal(t, 40, getSLITrafficBalanceMaxDeviationThreshold(monitorWithAnnotations(map[string]string{
		v1alpha1.MonitorSLITrafficBalanceMaxDeviationPercentageAnnotation: "-5",
	})))
	assert.Equal(t, 40, getSLITrafficBalanceMaxDeviationThreshold(monitorWithAnnotations(map[string]string{
		v1alpha1.MonitorSLITrafficBalanceMaxDeviationPercentageAnnotation: "not-a-number",
	})))
}
