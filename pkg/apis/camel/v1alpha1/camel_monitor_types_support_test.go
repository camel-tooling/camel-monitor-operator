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

package v1alpha1

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestAddCondition(t *testing.T) {
	old := metav1.NewTime(time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC))

	status := CamelMonitorStatus{}
	status.AddCondition(metav1.Condition{Type: ConditionTypeMetricsAvailable, Status: metav1.ConditionTrue, LastTransitionTime: old, Message: "old"})
	status.AddCondition(metav1.Condition{Type: ConditionTypeHealthy, Status: metav1.ConditionTrue, LastTransitionTime: old})

	// same status: transition time is kept, the rest of the condition is the new one
	status.AddCondition(metav1.Condition{Type: ConditionTypeMetricsAvailable, Status: metav1.ConditionTrue, Message: "new"})
	// status changed: transition time is updated
	status.AddCondition(metav1.Condition{Type: ConditionTypeHealthy, Status: metav1.ConditionFalse})
	// new condition: transition time is set
	status.AddCondition(metav1.Condition{Type: ConditionTypeCPUPressure, Status: metav1.ConditionFalse})

	assert.Len(t, status.Conditions, 3, "conditions of the same type must be replaced, not appended")

	monitored := status.GetCondition(ConditionTypeMetricsAvailable)
	assert.Equal(t, old, monitored.LastTransitionTime)
	assert.Equal(t, "new", monitored.Message)
	assert.True(t, status.GetCondition(ConditionTypeHealthy).LastTransitionTime.After(old.Time))
	assert.False(t, status.GetCondition(ConditionTypeCPUPressure).LastTransitionTime.IsZero())
}

func TestRemoveCondition(t *testing.T) {
	status := CamelMonitorStatus{}
	status.AddCondition(metav1.Condition{Type: ConditionTypeMetricsAvailable, Status: metav1.ConditionTrue})
	status.AddCondition(metav1.Condition{Type: ConditionTypeCPUPressure, Status: metav1.ConditionFalse})
	status.AddCondition(metav1.Condition{Type: ConditionTypeMemoryPressure, Status: metav1.ConditionFalse})

	status.RemoveCondition(ConditionTypeCPUPressure, ConditionTypeMemoryPressure, ConditionTypeGrafanaDashboard)

	assert.Len(t, status.Conditions, 1)
	assert.NotNil(t, status.GetCondition(ConditionTypeMetricsAvailable))
	assert.Nil(t, status.GetCondition(ConditionTypeCPUPressure))
	assert.Nil(t, status.GetCondition(ConditionTypeMemoryPressure))
}

func TestSetPressureCondition(t *testing.T) {
	status := CamelMonitorStatus{}

	// no pressure condition available: no aggregated condition either
	status.SetPressureCondition()
	assert.Nil(t, status.GetCondition(ConditionTypePressure))

	// all pressure conditions False
	status.AddCondition(metav1.Condition{Type: ConditionTypeMemoryPressure, Status: metav1.ConditionFalse})
	status.AddCondition(metav1.Condition{Type: ConditionTypeCPUPressure, Status: metav1.ConditionFalse})
	status.AddCondition(metav1.Condition{Type: ConditionTypeFilePressure, Status: metav1.ConditionFalse})
	status.SetPressureCondition()
	pressure := status.GetCondition(ConditionTypePressure)
	require.NotNil(t, pressure)
	assert.Equal(t, metav1.ConditionFalse, pressure.Status)
	assert.Equal(t, "No pressure detected", pressure.Message)

	// any pressure condition True
	status.AddCondition(metav1.Condition{Type: ConditionTypeCPUPressure, Status: metav1.ConditionTrue})
	status.SetPressureCondition()
	pressure = status.GetCondition(ConditionTypePressure)
	require.NotNil(t, pressure)
	assert.Equal(t, metav1.ConditionTrue, pressure.Status)
	assert.Equal(t, "Pressure detected: CPUPressure", pressure.Message)

	// all pressure conditions True
	status.AddCondition(metav1.Condition{Type: ConditionTypeMemoryPressure, Status: metav1.ConditionTrue})
	status.AddCondition(metav1.Condition{Type: ConditionTypeFilePressure, Status: metav1.ConditionTrue})
	status.SetPressureCondition()
	pressure = status.GetCondition(ConditionTypePressure)
	require.NotNil(t, pressure)
	assert.Equal(t, metav1.ConditionTrue, pressure.Status)
	assert.Equal(t, "Pressure detected: MemoryPressure, CPUPressure, FilePressure", pressure.Message)

	// pressure conditions removed: the aggregated condition must not report a stale value
	status.RemoveCondition(PressureConditionTypes()...)
	status.SetPressureCondition()
	assert.Nil(t, status.GetCondition(ConditionTypePressure))
}

func TestSetPressureConditionIgnoresOtherConditions(t *testing.T) {
	status := CamelMonitorStatus{}
	status.AddCondition(metav1.Condition{Type: ConditionTypeUpgradeAvailable, Status: metav1.ConditionTrue})
	status.AddCondition(metav1.Condition{Type: ConditionTypeMemoryPressure, Status: metav1.ConditionFalse})

	status.SetPressureCondition()

	assert.Equal(t, metav1.ConditionFalse, status.GetCondition(ConditionTypePressure).Status)
}

func TestImportNamespaceCamelAnnotations(t *testing.T) {
	cmon := NewCamelMonitor("default", "my-app")
	cmon.Annotations = map[string]string{
		MonitorImportedKindLabel:                "Deployment",
		MonitorImportedNameLabel:                "my-deploy",
		MonitorPollingIntervalSecondsAnnotation: "15",
	}

	cmon.ImportNamespaceCamelAnnotations(map[string]string{
		MonitorPollingIntervalSecondsAnnotation:       "45",
		MonitorObservabilityServicesHealthPorts:       "9090",
		MonitorSLIExchangeErrorPercentageAnnotation:   "25",
		MonitorSLIExchangeWarningPercentageAnnotation: "10",
		MonitorImportedNameLabel:                      "should-not-overwrite",
		"camel.apache.org/custom-unrelated":           "ignored",
		"other.io/annotation":                         "ignored",
	})

	// Application-level annotation wins over namespace-level annotation
	assert.Equal(t, "15", cmon.Annotations[MonitorPollingIntervalSecondsAnnotation])
	// Namespace-level feature configuration annotations are imported
	assert.Equal(t, "9090", cmon.Annotations[MonitorObservabilityServicesHealthPorts])
	assert.Equal(t, "25", cmon.Annotations[MonitorSLIExchangeErrorPercentageAnnotation])
	assert.Equal(t, "10", cmon.Annotations[MonitorSLIExchangeWarningPercentageAnnotation])
	// Internal and non-configuration annotations are ignored
	assert.Equal(t, "my-deploy", cmon.Annotations[MonitorImportedNameLabel])
	assert.NotContains(t, cmon.Annotations, "camel.apache.org/custom-unrelated")
	assert.NotContains(t, cmon.Annotations, "other.io/annotation")
}
