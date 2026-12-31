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

package platform

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/camel-tooling/camel-monitor-operator/pkg/apis/camel/v1alpha1"
	"github.com/camel-tooling/camel-monitor-operator/pkg/util/defaults"
	"github.com/camel-tooling/camel-monitor-operator/pkg/util/log"
)

const (
	OperatorWatchNamespaceEnvVariable       = "WATCH_NAMESPACE"
	OperatorNamespaceEnvVariable            = "NAMESPACE"
	createPrometheusPodMonitorEnvVariable   = "CREATE_PROMETHEUS_POD_MONITOR"
	createPrometheusRulesEnvVariable        = "CREATE_PROMETHEUS_RULE"
	createGrafanaDashboardEnvVariable       = "CREATE_GRAFANA_DASHBOARD"
	PrometheusLabelEnvVariable              = "PROMETHEUS_LABEL"
	PrometheusRuleLabelEnvVariable          = "PROMETHEUS_RULE_LABEL"
	GrafanaLabelEnvVariable                 = "GRAFANA_LABEL"
	GrafanaDatasourceEnvVariable            = "GRAFANA_DS"
	maxIdleEnvVariable                      = "MAX_IDLE_SEC"
	checkVersionUpgradeEnvVariable          = "CHECK_VERSION_UPGRADE"
	mavenBaseRepoUrlEnvVariable             = "MAVEN_BASE_REPO_URL"
	clientQPSEnvVariable                    = "CLIENT_QPS"
	clientBurstEnvVariable                  = "CLIENT_BURST"
	maxConcurrentReconcilesEnvVariable      = "MAX_CONCURRENT_RECONCILES"
	PollingShufflePercentEnvVariable        = "POLLING_SHUFFLE_PERCENT"
	maxConcurrentPodInspectionsEnvVariable  = "MAX_CONCURRENT_POD_INSPECTIONS"
	EnableNamespaceConfigurationEnvVariable = "ENABLE_NAMESPACE_CONFIGURATION"

	CamelMonitorLabelSelector = "LABEL_SELECTOR"

	CamelMonitorPollIntervalSeconds                        = "POLL_INTERVAL_SECONDS"
	DefaultPollingIntervalSeconds                          = 60
	SLIExchangeErrorPercentage                             = "SLI_ERR_PERCENTAGE"
	defaultSLIExchangeErrorPercentage                      = 10
	SLIExchangeWarningPercentage                           = "SLI_WARN_PERCENTAGE"
	defaultSLIExchangeWarningPercentage                    = 5
	SLIExchangeDeviationErrorPercentage                    = "SLI_DEVIATION_ERR_PERCENTAGE"
	defaultSLIExchangeDeviationErrorPercentage             = 50
	SLIExchangeDeviationWarningPercentage                  = "SLI_DEVIATION_WARN_PERCENTAGE"
	defaultSLIExchangeDeviationWarningPercentage           = 25
	SLIExchangeDeviationEMAAlpha                           = "SLI_DEVIATION_EMA_ALPHA"
	defaultSLIExchangeDeviationEMAAlpha                    = 0.2
	SLIExchangeDeviationMinWarmupSamples                   = "SLI_DEVIATION_MIN_WARMUP_SAMPLES"
	defaultSLIExchangeDeviationMinWarmupSamples            = 5
	SLITrafficBalanceMaxDeviationPercentage                = "SLI_TRAFFIC_BALANCE_MAX_DEVIATION_PERCENTAGE"
	defaultSLITrafficBalanceMaxDeviationPercentage         = 20
	CamelMonitorObservabilityHealthPorts                   = "OBSERVABILITY_HEALTH_PORTS"
	CamelMonitorObservabilityMetricsPorts                  = "OBSERVABILITY_METRICS_PORTS"
	CamelMonitorObservabilityMetrics                       = "OBSERVABILITY_METRICS_ENDPOINTS"
	CamelMonitorObservabilityHealth                        = "OBSERVABILITY_HEALTH_ENDPOINTS"
	defaultGrafanaDatasource                               = "prometheus"
	defaultMaxIdleSec                              int     = 60
	defaultClientQPS                               float32 = 20
	defaultClientBurst                             int     = 200
	defaultMaxConcurrentReconciles                 int     = 1
	defaultMaxConcurrentPodInspections             int     = 5
	defaultPollingShufflePercent                   int     = 0

	OperatorLockName = "camel-monitor-lock"
)

var (
	defaultPrometheusLabels     = map[string]string{"camel.apache.org/prometheus": "camel-monitor-operator"}
	defaultGrafanaLabels        = map[string]string{"camel.apache.org/grafana": "camel-monitor-operator"}
	defaultPrometheusRuleLabels = map[string]string{"camel.apache.org/alerts": "camel-monitor-operator", "app": "camel-monitor"}
	// DefaultObservabilityHealth priority endpoints: camel opinionated convention, quarkus and spring boot respectively.
	DefaultObservabilityHealth = []string{"observe/health", "q/health", "actuator/health"}
	// DefaultObservabilityMetrics priority endpoints: camel opinionated convention, quarkus and spring boot respectively.
	DefaultObservabilityMetrics = []string{"observe/metrics", "q/metrics", "actuator/prometheus"}
	// DefaultObservabilityPorts priority ports: camel opinionated convention and quarkus/spring boot respectively.
	DefaultObservabilityPorts = []string{"9876", "8080"}
)

// IsCurrentOperatorGlobal returns true if the operator is configured to watch all namespaces.
func IsCurrentOperatorGlobal() bool {
	if watchNamespace, envSet := os.LookupEnv(OperatorWatchNamespaceEnvVariable); !envSet || strings.TrimSpace(watchNamespace) == "" {
		return true
	}

	return false
}

// GetOperatorNamespace returns the namespace where the current operator is located (if set).
func GetOperatorNamespace() string {
	if podNamespace, envSet := os.LookupEnv(OperatorNamespaceEnvVariable); envSet {
		return podNamespace
	}

	return ""
}

// GetCreatePrometheusPodMonitor returns the variable controlling the Prometheus Pod Monitor creation.
func GetCreatePrometheusPodMonitor() string {
	if create, envSet := os.LookupEnv(createPrometheusPodMonitorEnvVariable); envSet {
		return create
	}

	return ""
}

// GetCreatePrometheusRuleAlerts returns the variable controlling the PrometheusRule creation.
func GetCreatePrometheusRuleAlerts() string {
	if create, envSet := os.LookupEnv(createPrometheusRulesEnvVariable); envSet {
		return create
	}

	return ""
}

// GetCreateGrafanaDashboard returns the variable controlling the Grafana Dashboard creation.
func GetCreateGrafanaDashboard() string {
	if create, envSet := os.LookupEnv(createGrafanaDashboardEnvVariable); envSet {
		return create
	}

	return ""
}

// GetOperatorLockName returns the name of the lock lease that is electing a leader on the particular namespace.
func GetOperatorLockName(operatorID string) string {
	return operatorID + "-lock"
}

// GetMonitorLabelSelector returns the label selector used to determine a Camel application.
func GetMonitorLabelSelector() string {
	if labelSelector, envSet := os.LookupEnv(CamelMonitorLabelSelector); envSet && labelSelector != "" {
		return labelSelector
	}

	return v1alpha1.MonitorLabel
}

// GetPrometheusRuleLabels returns the label selector used to link a Prometheus PodMonitor to a Prometheus instance.
func GetPrometheusRuleLabels() map[string]string {
	return getLabelFromEnvVar(PrometheusRuleLabelEnvVariable, defaultPrometheusRuleLabels)
}

// GetPrometheusLabels returns the label selector used to link a Prometheus PodMonitor to a Prometheus instance.
func GetPrometheusLabels() map[string]string {
	return getLabelFromEnvVar(PrometheusLabelEnvVariable, defaultPrometheusLabels)
}

// GetGrafanaLabels returns the label selector used to link a GrafanaDashboard to a Grafana instance.
func GetGrafanaLabels() map[string]string {
	return getLabelFromEnvVar(GrafanaLabelEnvVariable, defaultGrafanaLabels)
}

func getLabelFromEnvVar(envVar string, defaultReturnLabels map[string]string) map[string]string {
	if varValue, envSet := os.LookupEnv(envVar); envSet && varValue != "" {
		split := strings.Split(varValue, "=")
		if len(split) == 2 {
			defaultReturnLabels[split[0]] = split[1]
		} else {
			log.Errorf(errors.New("could not parse"), "could not properly parse label environment variable %s, "+
				"fallback to default value %s", envVar, defaultReturnLabels)
		}
	}

	return defaultReturnLabels
}

// GetGrafanaDatasource returns the datasource to use for a GrafanaDashboard.
func GetGrafanaDatasource() string {
	if grafanaDatasourceEnvVar, envSet := os.LookupEnv(GrafanaDatasourceEnvVariable); envSet && grafanaDatasourceEnvVar != "" {
		return grafanaDatasourceEnvVar
	}

	return defaultGrafanaDatasource
}

// GetMaxIdle returns the max time expected for an application to be idle.
func GetMaxIdle() int {
	return getOperatorEnvAsInt(maxIdleEnvVariable, "max idle sec", defaultMaxIdleSec)
}

// getOperatorEnvAsInt returns a generic operator environment variable as an it. It fallbacks to default value if the env var is missing.
func getOperatorEnvAsInt(envVar, envVarDescription string, defaultValue int) int {
	if envVarVal, envSet := os.LookupEnv(envVar); envSet && envVarVal != "" {
		v, err := strconv.Atoi(envVarVal)
		if err == nil {
			return v
		} else {
			log.Errorf(err, "could not properly parse Operator env var %s, "+
				"fallback to default value %d", envVarDescription, defaultValue)
		}
	}

	return defaultValue
}

// getOperatorEnvAsFloat32 returns a generic operator environment variable as a float32. It fallbacks to default value if the env var is missing.
func getOperatorEnvAsFloat32(envVar, envVarDescription string, defaultValue float32) float32 {
	if envVarVal, envSet := os.LookupEnv(envVar); envSet && envVarVal != "" {
		v, err := strconv.ParseFloat(envVarVal, 32)
		if err == nil {
			return float32(v)
		} else {
			log.Errorf(err, "could not properly parse Operator env var %s, "+
				"fallback to default value %f", envVarDescription, defaultValue)
		}
	}

	return defaultValue
}

// getOperatorEnvAsFloat64 returns a generic operator environment variable as a float64. It fallbacks to default value if the env var is missing.
func getOperatorEnvAsFloat64(envVar, envVarDescription string, defaultValue float64) float64 {
	if envVarVal, envSet := os.LookupEnv(envVar); envSet && envVarVal != "" {
		v, err := strconv.ParseFloat(envVarVal, 64)
		if err == nil {
			return v
		}

		log.Errorf(err, "could not properly parse Operator env var %s, "+
			"fallback to default value %f", envVarDescription, defaultValue)
	}

	return defaultValue
}

// GetClientQPS returns the QPS used by the operator Kubernetes client-side throttling. It fallbacks to default value.
func GetClientQPS() float32 {
	return getOperatorEnvAsFloat32(clientQPSEnvVariable, "client QPS", defaultClientQPS)
}

// GetClientBurst returns the burst used by the operator Kubernetes client-side throttling. It fallbacks to default value.
func GetClientBurst() int {
	return getOperatorEnvAsInt(clientBurstEnvVariable, "client burst", defaultClientBurst)
}

// GetMaxConcurrentReconciles returns the max number of concurrent reconciles of the CamelMonitor controller. It fallbacks to default value.
func GetMaxConcurrentReconciles() int {
	return getOperatorEnvAsInt(maxConcurrentReconcilesEnvVariable, "max concurrent reconciles", defaultMaxConcurrentReconciles)
}

// GetMaxConcurrentPodInspections returns the max number of Pods of the same application scraped at the same time.
// It fallbacks to default value. Invalid values fallback to default and values lower than 1 are adjusted to it.
func GetMaxConcurrentPodInspections() int {
	inspections := getOperatorEnvAsInt(maxConcurrentPodInspectionsEnvVariable, "max concurrent Pod inspections", defaultMaxConcurrentPodInspections)

	return max(inspections, 1)
}

// GetPollingShufflePercent returns the percentage (0-100) of the polling interval used to spread the first monitoring of
// the CamelMonitors without any status when the operator starts, so that the load is balanced since the very beginning.
// Zero (default) disables the shuffle. Invalid values fallback to default and values out of range are adjusted to it.
func GetPollingShufflePercent() int {
	percent := getOperatorEnvAsInt(PollingShufflePercentEnvVariable, "polling shuffle percent", defaultPollingShufflePercent)

	return min(max(percent, 0), 100)
}

// getPollingIntervalSeconds returns the polling interval (in seconds) for the operator. It fallbacks to default value.
func getPollingIntervalSeconds() int {
	return getOperatorEnvAsInt(CamelMonitorPollIntervalSeconds, "polling interval configuration", DefaultPollingIntervalSeconds)
}

// GetPollingInterval returns the polling interval for the operator. It fallbacks to default value.
func GetPollingInterval() time.Duration {
	return time.Duration(getPollingIntervalSeconds()) * time.Second
}

// GetObservabilityHealthPorts returns the observability health port set for the operator. It fallbacks to default value.
func GetObservabilityHealthPorts() (bool, []string) {
	if observabilityHealthPortsEnvVar, envSet := os.LookupEnv(CamelMonitorObservabilityHealthPorts); envSet && observabilityHealthPortsEnvVar != "" {
		return false, strings.Split(observabilityHealthPortsEnvVar, ",")
	}

	return true, DefaultObservabilityPorts
}

// GetObservabilityMetricsPorts returns the observability metrics port set for the operator. It fallbacks to default value.
func GetObservabilityMetricsPorts() (bool, []string) {
	if observabilityMetricsPortsEnvVar, envSet := os.LookupEnv(CamelMonitorObservabilityMetricsPorts); envSet && observabilityMetricsPortsEnvVar != "" {
		return false, strings.Split(observabilityMetricsPortsEnvVar, ",")
	}

	return true, DefaultObservabilityPorts
}

// GetObservabilityMetricsEndpoints returns if the endpoint is the default one and the configured for the Prometheus metrics.
func GetObservabilityMetricsEndpoints() (bool, []string) {
	if observabilityMetricsEndpointEnvVar, envSet := os.LookupEnv(CamelMonitorObservabilityMetrics); envSet && observabilityMetricsEndpointEnvVar != "" {
		return false, strings.Split(observabilityMetricsEndpointEnvVar, ",")
	}

	return true, DefaultObservabilityMetrics
}

// GetObservabilityHealthEndpoints returns the endpoint configured for the health service.
func GetObservabilityHealthEndpoints() (bool, []string) {
	if observabilityHealthEndpointEnvVar, envSet := os.LookupEnv(CamelMonitorObservabilityHealth); envSet && observabilityHealthEndpointEnvVar != "" {
		return false, strings.Split(observabilityHealthEndpointEnvVar, ",")
	}

	return true, DefaultObservabilityHealth
}

// GetSLIExchangeErrorThreshold returns the SLI Exchange error threshold configuration. It fallbacks to default value.
func GetSLIExchangeErrorThreshold() int {
	return getOperatorEnvAsInt(SLIExchangeErrorPercentage, "SLI exchange error threshold", defaultSLIExchangeErrorPercentage)
}

// GetSLIExchangeWarningThreshold returns the SLI Exchange warning threshold configuration. It fallbacks to default value.
func GetSLIExchangeWarningThreshold() int {
	return getOperatorEnvAsInt(SLIExchangeWarningPercentage, "SLI exchange warning threshold", defaultSLIExchangeWarningPercentage)
}

// GetSLIExchangeDeviationErrorThreshold returns the SLI Exchange average deviation error threshold configuration. It fallbacks to default value.
func GetSLIExchangeDeviationErrorThreshold() int {
	return getOperatorEnvAsInt(SLIExchangeDeviationErrorPercentage, "SLI exchange deviation error threshold", defaultSLIExchangeDeviationErrorPercentage)
}

// GetSLIExchangeDeviationWarningThreshold returns the SLI Exchange average deviation warning threshold configuration. It fallbacks to default value.
func GetSLIExchangeDeviationWarningThreshold() int {
	return getOperatorEnvAsInt(SLIExchangeDeviationWarningPercentage, "SLI exchange deviation warning threshold", defaultSLIExchangeDeviationWarningPercentage)
}

// GetSLIExchangeDeviationEMAAlpha returns the EMA smoothing factor for SLI Exchange average deviation.
// Valid values are in (0, 1]; invalid or out-of-range values fallback to the default value.
func GetSLIExchangeDeviationEMAAlpha() float64 {
	alpha := getOperatorEnvAsFloat64(SLIExchangeDeviationEMAAlpha, "SLI exchange deviation EMA alpha", defaultSLIExchangeDeviationEMAAlpha)
	if alpha <= 0 || alpha > 1 {
		log.Errorf(errors.New("value out of range"), "SLI exchange deviation EMA alpha must be in (0, 1], fallback to default value %f", defaultSLIExchangeDeviationEMAAlpha)

		return defaultSLIExchangeDeviationEMAAlpha
	}

	return alpha
}

// GetSLIExchangeDeviationMinWarmupSamples returns the minimum number of samples required before evaluating SLI Exchange average deviation status.
// Values lower than 1 fallback to the default value.
func GetSLIExchangeDeviationMinWarmupSamples() int {
	samples := getOperatorEnvAsInt(SLIExchangeDeviationMinWarmupSamples, "SLI exchange deviation min warmup samples", defaultSLIExchangeDeviationMinWarmupSamples)
	if samples < 1 {
		log.Errorf(errors.New("value out of range"), "SLI exchange deviation min warmup samples must be >= 1, fallback to default value %d", defaultSLIExchangeDeviationMinWarmupSamples)

		return defaultSLIExchangeDeviationMinWarmupSamples
	}

	return samples
}

// GetSLITrafficBalanceMaxDeviationThreshold returns the maximum allowed percentage deviation from the per-Pod mean
// before TrafficBalanced is reported as False. Negative values fallback to the default value.
func GetSLITrafficBalanceMaxDeviationThreshold() int {
	threshold := getOperatorEnvAsInt(SLITrafficBalanceMaxDeviationPercentage, "SLI traffic balance max deviation threshold", defaultSLITrafficBalanceMaxDeviationPercentage)
	if threshold < 0 {
		log.Errorf(errors.New("value out of range"), "SLI traffic balance max deviation threshold must be >= 0, fallback to default value %d", defaultSLITrafficBalanceMaxDeviationPercentage)

		return defaultSLITrafficBalanceMaxDeviationPercentage
	}

	return threshold
}

// GetCheckVersionUpgrade returns the variable controlling the feature checking if a new Camel version is available.
func GetCheckVersionUpgrade() string {
	if check, envSet := os.LookupEnv(checkVersionUpgradeEnvVariable); envSet {
		return check
	}

	return ""
}

// GetMavenBaseRepoUrl returns the base repo for the check version upgrade feature or the default one provided at build time.
func GetMavenBaseRepoUrl() string {
	if base, envSet := os.LookupEnv(mavenBaseRepoUrlEnvVariable); envSet {
		return base
	}

	return defaults.DefaultMavenBaseRepo
}

// IsNamespaceConfigurationEnabled returns true if namespace-level configuration via Namespace annotations is enabled.
// It is disabled by default.
func IsNamespaceConfigurationEnabled() bool {
	if enabled, envSet := os.LookupEnv(EnableNamespaceConfigurationEnvVariable); envSet {
		return strings.EqualFold(enabled, "true")
	}

	return false
}
