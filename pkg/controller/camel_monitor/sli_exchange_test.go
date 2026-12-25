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
	"time"

	"github.com/camel-tooling/camel-monitor-operator/pkg/apis/camel/v1alpha1"
	"github.com/camel-tooling/camel-monitor-operator/pkg/platform"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestGetSLIExchangeSuccessRate(t *testing.T) {
	app := v1alpha1.RuntimeInfo{
		Exchange: &v1alpha1.ExchangeInfo{
			Total:  100,
			Failed: 5,
		},
	}

	target := v1alpha1.RuntimeInfo{
		Exchange: &v1alpha1.ExchangeInfo{
			Total:  200,
			Failed: 15,
		},
	}

	interval := 30 * time.Second

	// 10% failure rate: warning when error threshold is 20 and warning threshold is 5
	result := getSLIExchangeSuccessRate(app, target, &interval, 20, 5)

	assert.NotNil(t, result)
	assert.Equal(t, 100, result.SamplingIntervalTotal)
	assert.Equal(t, 10, result.SamplingIntervalFailed)
	assert.Equal(t, "90.00", result.SuccessPercentage)
	assert.Equal(t, v1alpha1.SLIExchangeStatusWarning, result.Status)

	// 10% failure rate: error when error threshold is 5
	result = getSLIExchangeSuccessRate(app, target, &interval, 5, 1)
	assert.Equal(t, v1alpha1.SLIExchangeStatusError, result.Status)

	// 10% failure rate: success when both thresholds are above it
	result = getSLIExchangeSuccessRate(app, target, &interval, 20, 10)
	assert.Equal(t, v1alpha1.SLIExchangeStatusSuccess, result.Status)
}

func TestGetSLIExchangeAverageDeviation(t *testing.T) {
	defaultCfg := sliDeviationConfig{
		errPerc:          50,
		warnPerc:         25,
		emaAlpha:         0.2,
		minWarmupSamples: 5,
	}

	t.Run("first sample initializes average without status", func(t *testing.T) {
		app := v1alpha1.RuntimeInfo{Exchange: &v1alpha1.ExchangeInfo{Total: 100}}
		target := v1alpha1.RuntimeInfo{Exchange: &v1alpha1.ExchangeInfo{Total: 200}}
		interval := 1 * time.Minute

		res := getSLIExchangeAverageDeviation(app, target, nil, &interval, defaultCfg)
		require.NotNil(t, res)
		assert.Equal(t, "100.00", res.CurrentTPM)
		assert.Equal(t, "100.00", res.AverageTPM)
		assert.Empty(t, res.DeviationPercentage)
		assert.Equal(t, 1, res.SamplesCount)
		assert.Empty(t, res.Status)
	})

	t.Run("normalizes 5 minute interval to per-minute TPM", func(t *testing.T) {
		app := v1alpha1.RuntimeInfo{Exchange: &v1alpha1.ExchangeInfo{Total: 0}}
		target := v1alpha1.RuntimeInfo{Exchange: &v1alpha1.ExchangeInfo{Total: 500}}
		interval := 5 * time.Minute

		res := getSLIExchangeAverageDeviation(app, target, nil, &interval, defaultCfg)
		require.NotNil(t, res)
		assert.Equal(t, "100.00", res.CurrentTPM)
		assert.Equal(t, "100.00", res.AverageTPM)
	})

	t.Run("normalizes 30 second interval to per-minute TPM", func(t *testing.T) {
		app := v1alpha1.RuntimeInfo{Exchange: &v1alpha1.ExchangeInfo{Total: 0}}
		target := v1alpha1.RuntimeInfo{Exchange: &v1alpha1.ExchangeInfo{Total: 50}}
		interval := 30 * time.Second

		res := getSLIExchangeAverageDeviation(app, target, nil, &interval, defaultCfg)
		require.NotNil(t, res)
		assert.Equal(t, "100.00", res.CurrentTPM)
		assert.Equal(t, "100.00", res.AverageTPM)
	})

	t.Run("warmup suppresses status until minimum samples reached", func(t *testing.T) {
		prev := &v1alpha1.SLIExchangeAverageDeviation{
			AverageTPM:   "100.00",
			SamplesCount: 3,
		}
		app := v1alpha1.RuntimeInfo{Exchange: &v1alpha1.ExchangeInfo{Total: 100}}
		target := v1alpha1.RuntimeInfo{Exchange: &v1alpha1.ExchangeInfo{Total: 300}}
		interval := 1 * time.Minute

		res := getSLIExchangeAverageDeviation(app, target, prev, &interval, defaultCfg)
		require.NotNil(t, res)
		assert.Equal(t, "200.00", res.CurrentTPM)
		assert.Equal(t, "120.00", res.AverageTPM)
		assert.Equal(t, "100.00", res.DeviationPercentage)
		assert.Equal(t, 4, res.SamplesCount)
		assert.Empty(t, res.Status)
	})

	t.Run("respects custom EMA alpha and warmup samples", func(t *testing.T) {
		customCfg := sliDeviationConfig{
			errPerc:          50,
			warnPerc:         25,
			emaAlpha:         0.5,
			minWarmupSamples: 2,
		}
		prev := &v1alpha1.SLIExchangeAverageDeviation{
			AverageTPM:   "100.00",
			SamplesCount: 1,
		}
		app := v1alpha1.RuntimeInfo{Exchange: &v1alpha1.ExchangeInfo{Total: 100}}
		target := v1alpha1.RuntimeInfo{Exchange: &v1alpha1.ExchangeInfo{Total: 300}}
		interval := 1 * time.Minute

		res := getSLIExchangeAverageDeviation(app, target, prev, &interval, customCfg)
		require.NotNil(t, res)
		assert.Equal(t, "200.00", res.CurrentTPM)
		assert.Equal(t, "150.00", res.AverageTPM)
		assert.Equal(t, "100.00", res.DeviationPercentage)
		assert.Equal(t, 2, res.SamplesCount)
		assert.Equal(t, v1alpha1.SLIExchangeAverageDeviationStatusError, res.Status)
	})

	t.Run("evaluates success, warning, and error for spikes and drops after warmup", func(t *testing.T) {
		prev := &v1alpha1.SLIExchangeAverageDeviation{
			AverageTPM:   "100.00",
			SamplesCount: 5,
		}
		interval := 1 * time.Minute

		// +10% -> Success
		res := getSLIExchangeAverageDeviation(
			v1alpha1.RuntimeInfo{Exchange: &v1alpha1.ExchangeInfo{Total: 0}},
			v1alpha1.RuntimeInfo{Exchange: &v1alpha1.ExchangeInfo{Total: 110}},
			prev, &interval, defaultCfg,
		)
		assert.Equal(t, "10.00", res.DeviationPercentage)
		assert.Equal(t, v1alpha1.SLIExchangeAverageDeviationStatusSuccess, res.Status)

		// +35% spike -> Warning
		res = getSLIExchangeAverageDeviation(
			v1alpha1.RuntimeInfo{Exchange: &v1alpha1.ExchangeInfo{Total: 0}},
			v1alpha1.RuntimeInfo{Exchange: &v1alpha1.ExchangeInfo{Total: 135}},
			prev, &interval, defaultCfg,
		)
		assert.Equal(t, "35.00", res.DeviationPercentage)
		assert.Equal(t, v1alpha1.SLIExchangeAverageDeviationStatusWarning, res.Status)

		// +60% spike -> Error
		res = getSLIExchangeAverageDeviation(
			v1alpha1.RuntimeInfo{Exchange: &v1alpha1.ExchangeInfo{Total: 0}},
			v1alpha1.RuntimeInfo{Exchange: &v1alpha1.ExchangeInfo{Total: 160}},
			prev, &interval, defaultCfg,
		)
		assert.Equal(t, "60.00", res.DeviationPercentage)
		assert.Equal(t, v1alpha1.SLIExchangeAverageDeviationStatusError, res.Status)

		// -35% drop -> Warning
		res = getSLIExchangeAverageDeviation(
			v1alpha1.RuntimeInfo{Exchange: &v1alpha1.ExchangeInfo{Total: 0}},
			v1alpha1.RuntimeInfo{Exchange: &v1alpha1.ExchangeInfo{Total: 65}},
			prev, &interval, defaultCfg,
		)
		assert.Equal(t, "-35.00", res.DeviationPercentage)
		assert.Equal(t, v1alpha1.SLIExchangeAverageDeviationStatusWarning, res.Status)

		// -60% drop -> Error
		res = getSLIExchangeAverageDeviation(
			v1alpha1.RuntimeInfo{Exchange: &v1alpha1.ExchangeInfo{Total: 0}},
			v1alpha1.RuntimeInfo{Exchange: &v1alpha1.ExchangeInfo{Total: 40}},
			prev, &interval, defaultCfg,
		)
		assert.Equal(t, "-60.00", res.DeviationPercentage)
		assert.Equal(t, v1alpha1.SLIExchangeAverageDeviationStatusError, res.Status)
	})

	t.Run("preserves previous baseline on negative delta (pod restart)", func(t *testing.T) {
		prev := &v1alpha1.SLIExchangeAverageDeviation{
			CurrentTPM:   "100.00",
			AverageTPM:   "100.00",
			SamplesCount: 6,
			Status:       v1alpha1.SLIExchangeAverageDeviationStatusSuccess,
		}
		app := v1alpha1.RuntimeInfo{Exchange: &v1alpha1.ExchangeInfo{Total: 500}}
		target := v1alpha1.RuntimeInfo{Exchange: &v1alpha1.ExchangeInfo{Total: 10}}
		interval := 1 * time.Minute

		res := getSLIExchangeAverageDeviation(app, target, prev, &interval, defaultCfg)
		require.NotNil(t, res)
		assert.Equal(t, prev.AverageTPM, res.AverageTPM)
		assert.Equal(t, prev.SamplesCount, res.SamplesCount)
		assert.Equal(t, prev.Status, res.Status)
	})

	t.Run("handles idle app with zero average without division by zero", func(t *testing.T) {
		prev := &v1alpha1.SLIExchangeAverageDeviation{
			CurrentTPM:   "0.00",
			AverageTPM:   "0.00",
			SamplesCount: 6,
		}
		app := v1alpha1.RuntimeInfo{Exchange: &v1alpha1.ExchangeInfo{Total: 0}}
		target := v1alpha1.RuntimeInfo{Exchange: &v1alpha1.ExchangeInfo{Total: 0}}
		interval := 1 * time.Minute

		res := getSLIExchangeAverageDeviation(app, target, prev, &interval, defaultCfg)
		require.NotNil(t, res)
		assert.Equal(t, "0.00", res.CurrentTPM)
		assert.Equal(t, "0.00", res.AverageTPM)
		assert.Empty(t, res.DeviationPercentage)
		assert.Empty(t, res.Status)
	})

	t.Run("preserves previous baseline on zero or nil interval", func(t *testing.T) {
		prev := &v1alpha1.SLIExchangeAverageDeviation{
			AverageTPM:   "100.00",
			SamplesCount: 5,
		}
		app := v1alpha1.RuntimeInfo{Exchange: &v1alpha1.ExchangeInfo{Total: 0}}
		target := v1alpha1.RuntimeInfo{Exchange: &v1alpha1.ExchangeInfo{Total: 50}}
		zero := time.Duration(0)

		assert.Equal(t, prev, getSLIExchangeAverageDeviation(app, target, prev, nil, defaultCfg))
		assert.Equal(t, prev, getSLIExchangeAverageDeviation(app, target, prev, &zero, defaultCfg))
	})
}

func TestGetSamplingInterval(t *testing.T) {
	fallback := 60 * time.Second
	assert.Equal(t, fallback, getSamplingInterval(nil, fallback))

	past := metav1.NewTime(time.Now().Add(-2 * time.Minute))
	elapsed := getSamplingInterval(&past, fallback)
	assert.GreaterOrEqual(t, elapsed, 2*time.Minute)

	future := metav1.NewTime(time.Now().Add(2 * time.Minute))
	assert.Equal(t, fallback, getSamplingInterval(&future, fallback))
}

func TestGetSLIExchangeErrorThreshold(t *testing.T) {
	t.Setenv(platform.SLIExchangeErrorPercentage, "7")

	assert.Equal(t, 7, getSLIExchangeErrorThreshold(monitorWithAnnotations(nil)))
	assert.Equal(t, 7, getSLIExchangeErrorThreshold(monitorWithAnnotations(map[string]string{
		v1alpha1.MonitorSLIExchangeErrorPercentageAnnotation: "",
	})))
	assert.Equal(t, 20, getSLIExchangeErrorThreshold(monitorWithAnnotations(map[string]string{
		v1alpha1.MonitorSLIExchangeErrorPercentageAnnotation: "20",
	})))
	assert.Equal(t, 7, getSLIExchangeErrorThreshold(monitorWithAnnotations(map[string]string{
		v1alpha1.MonitorSLIExchangeErrorPercentageAnnotation: "not-a-number",
	})))
}

func TestGetSLIExchangeWarningThreshold(t *testing.T) {
	t.Setenv(platform.SLIExchangeWarningPercentage, "15")

	assert.Equal(t, 15, getSLIExchangeWarningThreshold(monitorWithAnnotations(nil)))
	assert.Equal(t, 15, getSLIExchangeWarningThreshold(monitorWithAnnotations(map[string]string{
		v1alpha1.MonitorSLIExchangeWarningPercentageAnnotation: "",
	})))
	assert.Equal(t, 40, getSLIExchangeWarningThreshold(monitorWithAnnotations(map[string]string{
		v1alpha1.MonitorSLIExchangeWarningPercentageAnnotation: "40",
	})))
	assert.Equal(t, 15, getSLIExchangeWarningThreshold(monitorWithAnnotations(map[string]string{
		v1alpha1.MonitorSLIExchangeWarningPercentageAnnotation: "not-a-number",
	})))
}

func TestGetSLIExchangeDeviationErrorThreshold(t *testing.T) {
	t.Setenv(platform.SLIExchangeDeviationErrorPercentage, "60")

	assert.Equal(t, 60, getSLIExchangeDeviationErrorThreshold(monitorWithAnnotations(nil)))
	assert.Equal(t, 60, getSLIExchangeDeviationErrorThreshold(monitorWithAnnotations(map[string]string{
		v1alpha1.MonitorSLIExchangeDeviationErrorPercentageAnnotation: "",
	})))
	assert.Equal(t, 80, getSLIExchangeDeviationErrorThreshold(monitorWithAnnotations(map[string]string{
		v1alpha1.MonitorSLIExchangeDeviationErrorPercentageAnnotation: "80",
	})))
	assert.Equal(t, 60, getSLIExchangeDeviationErrorThreshold(monitorWithAnnotations(map[string]string{
		v1alpha1.MonitorSLIExchangeDeviationErrorPercentageAnnotation: "not-a-number",
	})))
}

func TestGetSLIExchangeDeviationWarningThreshold(t *testing.T) {
	t.Setenv(platform.SLIExchangeDeviationWarningPercentage, "30")

	assert.Equal(t, 30, getSLIExchangeDeviationWarningThreshold(monitorWithAnnotations(nil)))
	assert.Equal(t, 30, getSLIExchangeDeviationWarningThreshold(monitorWithAnnotations(map[string]string{
		v1alpha1.MonitorSLIExchangeDeviationWarningPercentageAnnotation: "",
	})))
	assert.Equal(t, 45, getSLIExchangeDeviationWarningThreshold(monitorWithAnnotations(map[string]string{
		v1alpha1.MonitorSLIExchangeDeviationWarningPercentageAnnotation: "45",
	})))
	assert.Equal(t, 30, getSLIExchangeDeviationWarningThreshold(monitorWithAnnotations(map[string]string{
		v1alpha1.MonitorSLIExchangeDeviationWarningPercentageAnnotation: "not-a-number",
	})))
}

func TestGetSLIExchangeDeviationEMAAlpha(t *testing.T) {
	t.Setenv(platform.SLIExchangeDeviationEMAAlpha, "0.3")

	assert.InDelta(t, 0.3, getSLIExchangeDeviationEMAAlpha(monitorWithAnnotations(nil)), 0.0001)
	assert.InDelta(t, 0.3, getSLIExchangeDeviationEMAAlpha(monitorWithAnnotations(map[string]string{
		v1alpha1.MonitorSLIExchangeDeviationEMAAlphaAnnotation: "",
	})), 0.0001)
	assert.InDelta(t, 0.5, getSLIExchangeDeviationEMAAlpha(monitorWithAnnotations(map[string]string{
		v1alpha1.MonitorSLIExchangeDeviationEMAAlphaAnnotation: "0.5",
	})), 0.0001)
	assert.InDelta(t, 0.3, getSLIExchangeDeviationEMAAlpha(monitorWithAnnotations(map[string]string{
		v1alpha1.MonitorSLIExchangeDeviationEMAAlphaAnnotation: "0",
	})), 0.0001)
	assert.InDelta(t, 0.3, getSLIExchangeDeviationEMAAlpha(monitorWithAnnotations(map[string]string{
		v1alpha1.MonitorSLIExchangeDeviationEMAAlphaAnnotation: "1.5",
	})), 0.0001)
	assert.InDelta(t, 0.3, getSLIExchangeDeviationEMAAlpha(monitorWithAnnotations(map[string]string{
		v1alpha1.MonitorSLIExchangeDeviationEMAAlphaAnnotation: "not-a-number",
	})), 0.0001)
}

func TestGetSLIExchangeDeviationMinWarmupSamples(t *testing.T) {
	t.Setenv(platform.SLIExchangeDeviationMinWarmupSamples, "8")

	assert.Equal(t, 8, getSLIExchangeDeviationMinWarmupSamples(monitorWithAnnotations(nil)))
	assert.Equal(t, 8, getSLIExchangeDeviationMinWarmupSamples(monitorWithAnnotations(map[string]string{
		v1alpha1.MonitorSLIExchangeDeviationMinWarmupSamplesAnnotation: "",
	})))
	assert.Equal(t, 3, getSLIExchangeDeviationMinWarmupSamples(monitorWithAnnotations(map[string]string{
		v1alpha1.MonitorSLIExchangeDeviationMinWarmupSamplesAnnotation: "3",
	})))
	assert.Equal(t, 8, getSLIExchangeDeviationMinWarmupSamples(monitorWithAnnotations(map[string]string{
		v1alpha1.MonitorSLIExchangeDeviationMinWarmupSamplesAnnotation: "0",
	})))
	assert.Equal(t, 8, getSLIExchangeDeviationMinWarmupSamples(monitorWithAnnotations(map[string]string{
		v1alpha1.MonitorSLIExchangeDeviationMinWarmupSamplesAnnotation: "not-a-number",
	})))
}
