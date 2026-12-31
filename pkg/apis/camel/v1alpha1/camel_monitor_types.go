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
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	// AppKind --.
	AppKind string = "CamelMonitor"
	// PodStatusUP --.
	PodStatusUP string = "UP"
)

// NOTE: json tags are required.  Any new fields you add must have json tags for the fields to be serialized.
// Important: Run "make generate" to regenerate code after modifying this file

// +genclient
// +kubebuilder:object:root=true
// +kubebuilder:resource:path=camelmonitors,scope=Namespaced,shortName=cmon,categories=camel
// +kubebuilder:printcolumn:name="Runtime",type=string,JSONPath=`.status.runtimeSummary.runtimeProvider`,description="The runtime provider"
// +kubebuilder:printcolumn:name="Version",type=string,JSONPath=`.status.runtimeSummary.runtimeVersion`,description="The runtime version"
// +kubebuilder:printcolumn:name="Camel",type=string,JSONPath=`.status.runtimeSummary.camelVersion`,description="The Camel version"
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`,description="The Camel App phase"
// +kubebuilder:printcolumn:name="Replicas",type=string,JSONPath=`.status.replicas`,description="The Camel App Pods"
// +kubebuilder:printcolumn:name="Exchanges",type=string,JSONPath=`.status.runtimeSummary.exchange.total`,description="Total exchanges"
// +kubebuilder:printcolumn:name="Healthy",type=string,JSONPath=`.status.conditions[?(@.type=="Healthy")].status`
// +kubebuilder:printcolumn:name="Pressure",type=string,JSONPath=`.status.conditions[?(@.type=="Pressure")].status`,description="True if any pressure condition is True"
// +kubebuilder:printcolumn:name="Upgrade available",type=string,JSONPath=`.status.conditions[?(@.type=="UpgradeAvailable")].status`
// +kubebuilder:printcolumn:name="Exchange SLI",type=string,JSONPath=`.status.sliExchangeSuccessRate.status`,description="The success rate SLI"
// +kubebuilder:printcolumn:name="Last Exchange",type=date,JSONPath=`.status.runtimeSummary.exchange.lastTimestamp`,description="Last exchange age"
// +kubebuilder:subresource:status
// +kubebuilder:storageversion

// CamelMonitor is the Schema for the Camel Applications API.
// It represents a monitored Apache Camel application (backed by a Kubernetes Deployment or CronJob)
// and exposes health, runtime, exchange throughput, SLI, and resource pressure telemetry in its status
// so operators and diagnostic agents can assess application health without querying Pods directly.
type CamelMonitor struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec defines the desired CamelMonitor configuration (currently empty as monitoring is driven by
	// the backing workload and annotations).
	Spec CamelMonitorSpec `json:"spec,omitempty"`
	// Status holds the observed diagnostic state of the monitored Camel application,
	// updated on each polling cycle.
	Status CamelMonitorStatus `json:"status,omitempty"`
}

// CamelMonitorSpec specifies the configuration of a CamelMonitor resource.
type CamelMonitorSpec struct {
}

// CamelMonitorStatus defines the observed diagnostic state of a monitored Camel application.
// For quick triage: inspect Phase for replica availability,
// Conditions for aggregated health/metrics/pressure/upgrade signals,
// SliExchangeSuccessRate for recent message failure rates, RuntimeSummary for cumulative exchange totals, and Pods for per-Pod root causes.
type CamelMonitorStatus struct {
	// Phase is the high-level lifecycle phase of the backing workload:
	// "Running" when all desired replicas are available (Deployment) or a Job is active (CronJob);
	// "Error" when fewer than the desired replicas are available;
	// "Paused" when scaled to 0 replicas (Deployment) or waiting for the next scheduled execution (CronJob).
	Phase CamelMonitorPhase `json:"phase,omitempty"`
	// Image is the container image used by the backing Camel application workload.
	Image string `json:"image,omitempty"`
	// Pods lists per-Pod health, runtime, exchange, and resource pressure telemetry for each Pod backing the application.
	// Inspect individual Pod entries (especially Ready, Reason, Runtime.Status, and Has*Pressure)
	// to pinpoint which Pod is unhealthy or failing scrapes.
	Pods []PodInfo `json:"pods,omitempty"`
	// Replicas is the number of desired replicas (for Deployments) or currently active Jobs (for CronJobs).
	Replicas *int32 `json:"replicas,omitempty"`
	// RuntimeSummary aggregates runtime metadata (provider and versions) and sums exchange counters across all monitored Pods.
	// When the application is scaled to 0 (Phase="Paused"), the last known RuntimeSummary is preserved.
	RuntimeSummary *RuntimeInfo `json:"runtimeSummary,omitempty"`
	// SuccessRate reports the Service Level Indicator (SLI) for Camel exchange success rate computed over the latest polling interval.
	// Check Status ("Success", "Warning", "Error") and SamplingIntervalFailed to detect recent message processing regressions.
	SuccessRate *SLIExchangeSuccessRate `json:"sliExchangeSuccessRate,omitempty"`
	// AverageDeviation reports the Service Level Indicator (SLI) for Camel exchange throughput (exchanges per minute)
	// deviation compared against the application's running average TPM.
	AverageDeviation *SLIExchangeAverageDeviation `json:"sliExchangeAverageDeviation,omitempty"`
	// Conditions provide structured diagnostic signals for the application:
	// - "Healthy": True when all Pods report runtime health "UP"; False if any Pod is not ready or failed health checks;
	// Unknown if no active Pod exists.
	// - "MetricsAvailable": True when all ready Pods expose scrapeable metrics; False if scraping failed or a Pod is not ready;
	// Unknown if no active Pod exists.
	// - "Pressure": True when any of MemoryPressure, CPUPressure, or FilePressure is True (>=90% resource utilization on at least one Pod).
	// - "MemoryPressure", "CPUPressure", "FilePressure": Per-resource pressure conditions (>=90% of JVM heap, CPU limit, or open file descriptors).
	// - "UpgradeAvailable": True when a newer runtime BOM version is available (when version checking is enabled).
	// - "TrafficBalanced": True when exchange traffic is balanced across replicas; False when one or more replicas deviate beyond the configured threshold (omitted when fewer than 2 active replicas exist).
	// - "CronJobExecution": Scheduling and last/next execution status for CronJob-backed applications.
	// - "PrometheusPodMonitor", "GrafanaDashboard": Reconciliation outcome for optional Prometheus PodMonitor and Grafana dashboard resources.
	Conditions []metav1.Condition `json:"conditions,omitempty"`
	// LastMonitoredTime is the timestamp of the last completed monitoring cycle.
	// It is used to schedule the next polling cycle (including after an operator restart) and indicates how fresh the status data is.
	LastMonitoredTime *metav1.Time `json:"lastMonitoredTime,omitempty"`
}

// +kubebuilder:object:root=true

// CamelMonitorList contains a list of CamelMonitor resources.
type CamelMonitorList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`

	Items []CamelMonitor `json:"items"`
}

// CamelMonitorPhase represents the high-level lifecycle phase of the monitored Camel application.
type CamelMonitorPhase string

const (
	// CamelMonitorPhaseRunning indicates all desired replicas are available (Deployment) or a Job is actively running (CronJob).
	CamelMonitorPhaseRunning CamelMonitorPhase = "Running"
	// CamelMonitorPhaseError indicates the Deployment is degraded because fewer than the desired replicas are available.
	CamelMonitorPhaseError CamelMonitorPhase = "Error"
	// CamelMonitorPhasePaused indicates the Deployment is scaled to 0 replicas or the CronJob has no active Job currently running.
	CamelMonitorPhasePaused CamelMonitorPhase = "Paused"
)

// PodInfo contains per-Pod Kubernetes status, scraped observability endpoints, Camel runtime telemetry, and resource pressure indicators.
type PodInfo struct {
	// Name is the Kubernetes Pod name.
	Name string `json:"name,omitempty"`
	// InternalIP is the cluster-internal IP address of the Pod.
	InternalIP string `json:"internalIp,omitempty"`
	// Status is the Kubernetes Pod phase (e.g., "Pending", "Running", "Succeeded", "Failed", "Unknown").
	Status string `json:"status,omitempty"`
	// UptimeTimestamp is the timestamp when the Pod's Ready condition last transitioned (typically when the Pod became ready).
	UptimeTimestamp *metav1.Time `json:"uptimeTimestamp,omitempty"`
	// Ready indicates whether the Pod's Kubernetes Ready condition is True. Pods with Ready=false are not scraped for health or metrics.
	Ready bool `json:"ready,omitempty"`
	// Reason contains the error message when health or metrics endpoint scraping failed for this Pod; empty when scraping succeeded.
	Reason string `json:"reason,omitempty"`
	// ObservabilityService records the HTTP endpoints and ports discovered and used to scrape health and metrics from this Pod.
	ObservabilityService *ObservabilityServiceInfo `json:"observe,omitempty"`
	// Runtime contains Camel runtime metadata, health check status, and exchange counters scraped from this Pod.
	Runtime *RuntimeInfo `json:"runtime,omitempty"`
	// JolokiaEnabled is true if the Pod exposes a Jolokia JMX port for deeper JVM/Camel route inspection.
	JolokiaEnabled bool `json:"jolokiaEnabled,omitempty"`
	// ProcessCPUUsed is the current process CPU usage in millicores (formatted as a string integer, e.g., "14"),
	// derived from system_cpu_usage.
	ProcessCPUUsed *string `json:"processCPUUsed,omitempty"`
	// ProcessCPUMax is the container CPU limit in millicores (formatted as a string integer, e.g., "500") from the Pod spec;
	// omitted if no CPU limit is set.
	ProcessCPUMax *string `json:"processCPUMax,omitempty"`
	// JVMMemoryUsed is the current JVM heap memory used in bytes (from jvm_memory_used where area="heap").
	JVMMemoryUsed *int64 `json:"jvmMemoryUsed,omitempty"`
	// JVMMemoryMax is the maximum JVM heap memory in bytes (from jvm_memory_max where area="heap"), or -1 if unbounded.
	JVMMemoryMax *int64 `json:"jvmMemoryMax,omitempty"`
	// ProcessFilesOpen is the current number of open file descriptors (from process_files_open);
	// omitted if the runtime does not expose this metric.
	ProcessFilesOpen *int64 `json:"processFilesOpen,omitempty"`
	// ProcessFilesMax is the maximum number of open file descriptors allowed (from process_files_max);
	// omitted if the runtime does not expose this metric.
	ProcessFilesMax *int64 `json:"processFilesMax,omitempty"`
	// HasMemoryPressure is true when JVM heap utilization (jvmMemoryUsed / jvmMemoryMax) is >= 90%.
	HasMemoryPressure bool `json:"hasMemoryPressure,omitempty"`
	// HasCPUPressure is true when process CPU utilization (processCPUUsed / processCPUMax) is >= 90% (requires a container CPU limit).
	HasCPUPressure bool `json:"hasCPUPressure,omitempty"`
	// HasFilePressure is true when open file descriptor utilization (processFilesOpen / processFilesMax) is >= 90%.
	HasFilePressure bool `json:"hasFilePressure,omitempty"`
}

// RuntimeInfo contains Camel application runtime metadata, health status, and exchange counters.
type RuntimeInfo struct {
	// Status is the application health status reported by the Pod's health endpoint (e.g., "UP", "DOWN").
	// Populated per-Pod, omitted on RuntimeSummary.
	Status string `json:"status,omitempty"`
	// RuntimeProvider identifies the Camel runtime flavor ("Quarkus", "Spring-Boot", or "Main").
	RuntimeProvider string `json:"runtimeProvider,omitempty"`
	// RuntimeVersion is the version of the runtime platform (e.g., Quarkus platform version for Quarkus, Camel version for Main/Spring-Boot).
	RuntimeVersion string `json:"runtimeVersion,omitempty"`
	// CamelVersion is the Apache Camel core version running in the application.
	CamelVersion string `json:"camelVersion,omitempty"`
	// Exchange holds Camel message exchange counters (per-Pod or summed across all Pods in RuntimeSummary).
	Exchange *ExchangeInfo `json:"exchange,omitempty"`
}

// ObservabilityServiceInfo records the HTTP endpoints and ports used to scrape health and metrics from a Pod.
type ObservabilityServiceInfo struct {
	// HealthEndpoint is the HTTP path on the Pod that served the health check
	// (e.g., "/q/health", "/actuator/health", "/observe/health").
	HealthEndpoint string `json:"healthEndpoint,omitempty"`
	// HealthPort is the TCP port on the Pod used to scrape the health endpoint.
	HealthPort string `json:"healthPort,omitempty"`
	// MetricsEndpoint is the HTTP path on the Pod that served Prometheus metrics
	// (e.g., "/q/metrics", "/actuator/prometheus", "/observe/metrics").
	MetricsEndpoint string `json:"metricsEndpoint,omitempty"`
	// MetricsPort is the TCP port on the Pod used to scrape the metrics endpoint.
	MetricsPort string `json:"metricsPort,omitempty"`
}

// ExchangeInfo contains Camel message exchange counters and activity timestamps.
type ExchangeInfo struct {
	// Total is the cumulative number of Camel exchanges processed since startup.
	Total int `json:"total,omitempty"`
	// Succeeded is the cumulative number of Camel exchanges that completed without error.
	Succeeded int `json:"succeed,omitempty"`
	// Failed is the cumulative number of Camel exchanges that ended in failure.
	Failed int `json:"failed,omitempty"`
	// Pending is the number of currently inflight (uncompleted) Camel exchanges.
	// Persistently high values may indicate stalled routes or slow endpoints.
	Pending int `json:"pending,omitempty"`
	// LastTimestamp is the timestamp of the most recently processed exchange; useful for detecting idle or stalled applications.
	LastTimestamp *metav1.Time `json:"lastTimestamp,omitempty"`
}

// SLIExchangeStatus represents the evaluated health of the exchange success rate SLI.
type SLIExchangeStatus string

const (
	// SLIExchangeStatusError indicates the failure rate in the sampling interval exceeded the error threshold
	// (configured via the camel.apache.org/sli-exchange-error-percentage annotation, or the operator SLI_ERR_PERCENTAGE env var,
	// defaulting to 10%).
	SLIExchangeStatusError SLIExchangeStatus = "Error"
	// SLIExchangeStatusWarning indicates the failure rate in the sampling interval exceeded the warning threshold
	// (configured via the camel.apache.org/sli-exchange-warning-percentage annotation, or the operator SLI_WARN_PERCENTAGE env var,
	// defaulting to 5%)
	// without exceeding the error threshold.
	SLIExchangeStatusWarning SLIExchangeStatus = "Warning"
	// SLIExchangeStatusSuccess indicates the failure rate in the sampling interval is within acceptable thresholds
	// and at least one exchange was processed.
	SLIExchangeStatusSuccess SLIExchangeStatus = "Success"
)

// SLIExchangeSuccessRate contains the Service Level Indicator (SLI) metrics for Camel exchange success rate over the latest polling interval.
type SLIExchangeSuccessRate struct {
	// SuccessPercentage is the percentage of exchanges that succeeded during the sampling interval,
	// formatted to two decimal places (e.g., "99.50"). Empty if no exchanges occurred in the interval.
	SuccessPercentage string `json:"successPercentage,omitempty"`
	// SamplingIntervalDuration is the polling interval duration over which the exchange delta was measured.
	SamplingIntervalDuration *time.Duration `json:"samplingInterval,omitempty"`
	// SamplingIntervalTotal is the number of exchanges processed during the sampling interval.
	SamplingIntervalTotal int `json:"samplingIntervalTotal,omitempty"`
	// SamplingIntervalFailed is the number of exchanges that failed during the sampling interval.
	SamplingIntervalFailed int `json:"samplingIntervalFailed,omitempty"`
	// LastTimestamp is the timestamp of the most recent exchange observed at the end of the sampling interval.
	LastTimestamp *metav1.Time `json:"lastTimestamp,omitempty"`
	// Status is the evaluated SLI outcome ("Success", "Warning", or "Error") based on configured failure-rate thresholds;
	// empty when no exchanges occurred and failure rate is 0.
	Status SLIExchangeStatus `json:"status,omitempty"`
}

// SLIExchangeAverageDeviationStatus represents the evaluated health of the exchange average deviation SLI.
type SLIExchangeAverageDeviationStatus string

const (
	// SLIExchangeAverageDeviationStatusError indicates the absolute TPM deviation percentage exceeded the error threshold
	// (configured via the camel.apache.org/sli-exchange-deviation-error-percentage annotation, or the operator
	// SLI_DEVIATION_ERR_PERCENTAGE env var, defaulting to 50%).
	SLIExchangeAverageDeviationStatusError SLIExchangeAverageDeviationStatus = "Error"
	// SLIExchangeAverageDeviationStatusWarning indicates the absolute TPM deviation percentage exceeded the warning threshold
	// (configured via the camel.apache.org/sli-exchange-deviation-warning-percentage annotation, or the operator
	// SLI_DEVIATION_WARN_PERCENTAGE env var, defaulting to 25%) without exceeding the error threshold.
	SLIExchangeAverageDeviationStatusWarning SLIExchangeAverageDeviationStatus = "Warning"
	// SLIExchangeAverageDeviationStatusSuccess indicates the absolute TPM deviation percentage is within acceptable thresholds.
	SLIExchangeAverageDeviationStatusSuccess SLIExchangeAverageDeviationStatus = "Success"
)

// SLIExchangeAverageDeviation contains the Service Level Indicator (SLI) metrics for Camel exchange
// throughput (exchanges per minute) compared against the application's running average TPM.
type SLIExchangeAverageDeviation struct {
	// CurrentTPM is the number of exchanges per minute observed during the latest sampling interval,
	// formatted to two decimal places (e.g., "120.00").
	CurrentTPM string `json:"currentTPM,omitempty"`
	// AverageTPM is the running exponential moving average of exchanges per minute for this application,
	// formatted to two decimal places (e.g., "100.50").
	AverageTPM string `json:"averageTPM,omitempty"`
	// DeviationPercentage is the signed percentage deviation of CurrentTPM from the previous AverageTPM
	// (e.g., "20.00" for a 20% spike, "-30.00" for a 30% drop). Empty when no baseline average exists yet.
	DeviationPercentage string `json:"deviationPercentage,omitempty"`
	// SamplesCount is the number of valid sampling intervals accumulated in the running average.
	SamplesCount int `json:"samplesCount,omitempty"`
	// SamplingIntervalDuration is the elapsed duration over which CurrentTPM was measured.
	SamplingIntervalDuration *time.Duration `json:"samplingInterval,omitempty"`
	// LastTimestamp is the timestamp of the most recent exchange observed at the end of the sampling interval.
	LastTimestamp *metav1.Time `json:"lastTimestamp,omitempty"`
	// Status is the evaluated SLI outcome ("Success", "Warning", or "Error") based on configured deviation thresholds;
	// empty during warmup or when no baseline average exists.
	Status SLIExchangeAverageDeviationStatus `json:"status,omitempty"`
}
