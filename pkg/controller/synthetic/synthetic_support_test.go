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
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	v1alpha1 "github.com/camel-tooling/camel-monitor-operator/pkg/apis/camel/v1alpha1"
	"github.com/camel-tooling/camel-monitor-operator/pkg/internal"
	"github.com/camel-tooling/camel-monitor-operator/pkg/platform"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime/pkg/client"
)

func TestAllPodsReady(t *testing.T) {
	pods := []v1alpha1.PodInfo{
		{Ready: true},
		{Ready: true},
	}
	assert.True(t, allPodsReady(pods))

	pods[1].Ready = false
	assert.False(t, allPodsReady(pods))
}

func TestAllPodsUp(t *testing.T) {
	pods := []v1alpha1.PodInfo{
		{Runtime: &v1alpha1.RuntimeInfo{Status: v1alpha1.PodStatusUP}},
		{Runtime: &v1alpha1.RuntimeInfo{Status: v1alpha1.PodStatusUP}},
	}
	assert.True(t, allPodsUp(pods))

	pods[1].Runtime.Status = "DOWN"
	assert.False(t, allPodsUp(pods))
}

func TestSetHealthHttpError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	podInfo := &v1alpha1.PodInfo{}
	err := setHealth(t.Context(), *server.Client(), podInfo, "127.0.0.1",
		appObservabilityConf{HealthPorts: []string{"0"}, HealthEndpoints: []string{"/health"}})
	require.Error(t, err)
}

func TestSetHealthStatusOK(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"status":"Healthy"}`))
	}))
	defer server.Close()

	podInfo := &v1alpha1.PodInfo{
		ObservabilityService: &v1alpha1.ObservabilityServiceInfo{},
	}

	host, portStr, err := net.SplitHostPort(strings.TrimPrefix(server.URL, "http://"))
	require.NoError(t, err)

	err = setHealth(t.Context(), *server.Client(), podInfo, host,
		appObservabilityConf{HealthPorts: []string{portStr}, HealthEndpoints: []string{"/health"}})
	require.NoError(t, err)

	require.NotNil(t, podInfo.Runtime)
	require.Equal(t, "Healthy", podInfo.Runtime.Status)
}

func TestSetHealthStatus503(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		w.Write([]byte(`{"status":"Degraded"}`))
	}))
	defer server.Close()

	podInfo := &v1alpha1.PodInfo{
		ObservabilityService: &v1alpha1.ObservabilityServiceInfo{},
	}

	host, portStr, err := net.SplitHostPort(strings.TrimPrefix(server.URL, "http://"))
	require.NoError(t, err)

	err = setHealth(t.Context(), *server.Client(), podInfo, host,
		appObservabilityConf{HealthPorts: []string{portStr}, HealthEndpoints: []string{"/health"}})
	require.NoError(t, err)

	require.Equal(t, "Degraded", podInfo.Runtime.Status)
}

func TestSetHealthStatusNotFound(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`{"status":"Not found"}`))
	}))
	defer server.Close()

	podInfo := &v1alpha1.PodInfo{
		ObservabilityService: &v1alpha1.ObservabilityServiceInfo{},
	}

	host, portStr, err := net.SplitHostPort(strings.TrimPrefix(server.URL, "http://"))
	require.NoError(t, err)

	err = setHealth(t.Context(), *server.Client(), podInfo, host,
		appObservabilityConf{HealthPorts: []string{portStr}, HealthEndpoints: []string{"/health"}})
	require.Error(t, err)
	assert.Equal(t, "no valid health endpoint found", err.Error())
}

func TestSetHealthStatusAlternative(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/q/live":
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`{"status":"Healthy"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"status":"404 Not Found"}`))
		}
	}))
	defer server.Close()

	podInfo := &v1alpha1.PodInfo{
		ObservabilityService: &v1alpha1.ObservabilityServiceInfo{},
	}

	host, portStr, err := net.SplitHostPort(strings.TrimPrefix(server.URL, "http://"))
	require.NoError(t, err)

	err = setHealth(t.Context(), *server.Client(), podInfo, host,
		appObservabilityConf{HealthPorts: []string{portStr}, HealthEndpoints: []string{"observe/live", "q/live"}})
	require.NoError(t, err)

	require.NotNil(t, podInfo.Runtime)
	require.Equal(t, "q/live", podInfo.ObservabilityService.HealthEndpoint)
	require.Equal(t, "Healthy", podInfo.Runtime.Status)
}

func TestSetMetricsStatusOK(t *testing.T) {
	metricsPayload := `
# HELP app_info Application info
# TYPE app_info gauge
app_info{runtime="quarkus",version="1.0.0"} 1

# TYPE camel_exchanges_total counter
camel_exchanges_total 5

# TYPE camel_exchanges_failed_total counter
camel_exchanges_failed_total 1

# TYPE camel_exchanges_succeeded_total counter
camel_exchanges_succeeded_total 4

# TYPE camel_exchanges_inflight gauge
camel_exchanges_inflight 2

# TYPE camel_exchanges_last_timestamp gauge
camel_exchanges_last_timestamp 123456
`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Contains(t, r.Header.Get("Accept"), "text/plain")

		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(metricsPayload))
	}))
	defer server.Close()

	podInfo := &v1alpha1.PodInfo{
		ObservabilityService: &v1alpha1.ObservabilityServiceInfo{},
	}

	host, portStr, err := net.SplitHostPort(strings.TrimPrefix(server.URL, "http://"))
	require.NoError(t, err)

	err = setMetrics(t.Context(), *server.Client(), podInfo, host,
		appObservabilityConf{MetricsPorts: []string{portStr}, MetricsEndpoints: []string{"/metrics"}})
	require.NoError(t, err)

	// Verify endpoint + port set
	require.Equal(t, "/metrics", podInfo.ObservabilityService.MetricsEndpoint)
	require.Equal(t, portStr, podInfo.ObservabilityService.MetricsPort)

	// Verify runtime + exchange initialized
	require.NotNil(t, podInfo.Runtime)
	require.NotNil(t, podInfo.Runtime.Exchange)

	assert.Equal(t, 5, podInfo.Runtime.Exchange.Total)
	assert.Equal(t, 1, podInfo.Runtime.Exchange.Failed)
	assert.Equal(t, 4, podInfo.Runtime.Exchange.Succeeded)
	assert.Equal(t, 2, podInfo.Runtime.Exchange.Pending)
}

func TestSetMetricsMissing(t *testing.T) {
	metricsPayload := `bogus`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Contains(t, r.Header.Get("Accept"), "text/plain")

		switch r.URL.Path {
		case "actuator/prometheus":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(metricsPayload))
		default:
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"status":"404 Not Found"}`))
		}
	}))
	defer server.Close()

	podInfo := &v1alpha1.PodInfo{
		ObservabilityService: &v1alpha1.ObservabilityServiceInfo{},
	}

	host, portStr, err := net.SplitHostPort(strings.TrimPrefix(server.URL, "http://"))
	require.NoError(t, err)

	err = setMetrics(t.Context(), *server.Client(), podInfo, host,
		appObservabilityConf{MetricsPorts: []string{portStr}, MetricsEndpoints: []string{"/metrics"}})
	require.Error(t, err)
	assert.Equal(t, "no valid metrics endpoint found", err.Error())
}

func TestSetMetricsAlternative(t *testing.T) {
	metricsPayload := `
# HELP app_info Application info
# TYPE app_info gauge
app_info{runtime="quarkus",version="1.0.0"} 1

# TYPE camel_exchanges_total counter
camel_exchanges_total 5

# TYPE camel_exchanges_failed_total counter
camel_exchanges_failed_total 1

# TYPE camel_exchanges_succeeded_total counter
camel_exchanges_succeeded_total 4

# TYPE camel_exchanges_inflight gauge
camel_exchanges_inflight 2

# TYPE camel_exchanges_last_timestamp gauge
camel_exchanges_last_timestamp 123456
`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Contains(t, r.Header.Get("Accept"), "text/plain")
		switch r.URL.Path {
		case "/actuator/prometheus":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(metricsPayload))
		default:
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"status":"404 Not Found"}`))
		}
	}))
	defer server.Close()

	podInfo := &v1alpha1.PodInfo{
		ObservabilityService: &v1alpha1.ObservabilityServiceInfo{},
	}

	host, portStr, err := net.SplitHostPort(strings.TrimPrefix(server.URL, "http://"))
	require.NoError(t, err)

	err = setMetrics(t.Context(), *server.Client(), podInfo, host,
		appObservabilityConf{MetricsPorts: []string{portStr}, MetricsEndpoints: []string{"metrics", "q/metrics", "actuator/prometheus"}})
	require.NoError(t, err)

	// Verify endpoint + port set
	require.Equal(t, "actuator/prometheus", podInfo.ObservabilityService.MetricsEndpoint)
	require.Equal(t, portStr, podInfo.ObservabilityService.MetricsPort)

	// Verify runtime + exchange initialized
	require.NotNil(t, podInfo.Runtime)
	require.NotNil(t, podInfo.Runtime.Exchange)

	assert.Equal(t, 5, podInfo.Runtime.Exchange.Total)
	assert.Equal(t, 1, podInfo.Runtime.Exchange.Failed)
	assert.Equal(t, 4, podInfo.Runtime.Exchange.Succeeded)
	assert.Equal(t, 2, podInfo.Runtime.Exchange.Pending)
}

func TestSetMetricsStatusNotOK(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	podInfo := &v1alpha1.PodInfo{
		ObservabilityService: &v1alpha1.ObservabilityServiceInfo{},
	}

	host, portStr, err := net.SplitHostPort(strings.TrimPrefix(server.URL, "http://"))
	require.NoError(t, err)

	err = setMetrics(t.Context(), *server.Client(), podInfo, host,
		appObservabilityConf{MetricsPorts: []string{portStr}, MetricsEndpoints: []string{"/metrics"}})
	require.Error(t, err)
	require.Contains(t, err.Error(), "HTTP status not OK")
}

func TestGetObservabilityHealthPort(t *testing.T) {
	_, defaultPort := platform.GetObservabilityHealthPorts()

	tests := []struct {
		name        string
		annotations map[string]string
		expected    []string
		existing    string
	}{
		{
			name:        "nil annotations",
			annotations: nil,
			expected:    defaultPort,
		},
		{
			name:        "missing annotation",
			annotations: map[string]string{},
			expected:    defaultPort,
		},
		{
			name: "valid port",
			annotations: map[string]string{
				v1alpha1.MonitorObservabilityServicesHealthPorts: "9090",
			},
			expected: []string{"9090"},
		},
		{
			name:     "existing port",
			expected: []string{"8888"},
			existing: "8888",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			port := getObservabilityHealthPorts(tt.annotations, tt.existing)
			assert.Equal(t, tt.expected, port)
		})
	}
}

func TestGetObservabilityMetricsPort(t *testing.T) {
	_, defaultPort := platform.GetObservabilityMetricsPorts()

	tests := []struct {
		name        string
		annotations map[string]string
		expected    []string
		existing    string
	}{
		{
			name:        "nil annotations",
			annotations: nil,
			expected:    defaultPort,
		},
		{
			name:        "missing annotation",
			annotations: map[string]string{},
			expected:    defaultPort,
		},
		{
			name: "valid port",
			annotations: map[string]string{
				v1alpha1.MonitorObservabilityServicesMetricsPorts: "9090",
			},
			expected: []string{"9090"},
		},
		{
			name:     "existing port",
			expected: []string{"8888"},
			existing: "8888",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			port := getObservabilityMetricsPorts(tt.annotations, tt.existing)
			assert.Equal(t, tt.expected, port)
		})
	}
}

func TestGetObservabilityMetrics(t *testing.T) {
	_, defaultMetricsEndpoint := platform.GetObservabilityMetricsEndpoints()

	tests := []struct {
		name        string
		annotations map[string]string
		expected    []string
		existing    string
	}{
		{
			name:        "nil annotations",
			annotations: nil,
			expected:    defaultMetricsEndpoint,
		},
		{
			name:        "missing annotation",
			annotations: map[string]string{},
			expected:    defaultMetricsEndpoint,
		},
		{
			name: "valid metric",
			annotations: map[string]string{
				v1alpha1.MonitorObservabilityServicesMetricsEndpoint: "/my-special-metrics",
			},
			expected: []string{"/my-special-metrics"},
		},
		{
			name: "invalid metrics",
			annotations: map[string]string{
				v1alpha1.MonitorObservabilityServicesMetricsEndpoint: "",
			},
			expected: defaultMetricsEndpoint,
		},
		{
			name:     "existing metrics",
			expected: []string{"/existing"},
			existing: "/existing",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			endpt := getObservabilityMetricsEndpoint(tt.annotations, tt.existing)
			assert.Equal(t, tt.expected, endpt)
		})
	}
}

func TestGetObservabilityHealth(t *testing.T) {
	_, defaultHealthEndpoint := platform.GetObservabilityHealthEndpoints()

	tests := []struct {
		name        string
		annotations map[string]string
		expected    []string
		existing    string
	}{
		{
			name:        "nil annotations",
			annotations: nil,
			expected:    defaultHealthEndpoint,
		},
		{
			name:        "missing annotation",
			annotations: map[string]string{},
			expected:    defaultHealthEndpoint,
		},
		{
			name: "valid health",
			annotations: map[string]string{
				v1alpha1.MonitorObservabilityServicesHealthEndpoint: "/my-special-health",
			},
			expected: []string{"/my-special-health"},
		},
		{
			name: "invalid health",
			annotations: map[string]string{
				v1alpha1.MonitorObservabilityServicesHealthEndpoint: "",
			},
			expected: defaultHealthEndpoint,
		},
		{
			name:     "existing metrics",
			expected: []string{"/existing"},
			existing: "/existing",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			endpt := getObservabilityHealthEndpoints(tt.annotations, tt.existing)
			assert.Equal(t, tt.expected, endpt)
		})
	}
}

func TestInspectPods(t *testing.T) {
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-pod",
			Namespace: "default",
		},
		Status: corev1.PodStatus{
			Conditions: []corev1.PodCondition{
				{
					Type:               corev1.PodReady,
					Status:             corev1.ConditionTrue,
					LastTransitionTime: metav1.Now(),
				},
			},
		},
	}

	podInfo := &v1alpha1.PodInfo{}
	httpClient := http.Client{
		Timeout: time.Second,
	}
	// Use localhost with a wrong port to simulate failure
	conf := appObservabilityConf{
		HealthPorts:      []string{"-1"},
		MetricsPorts:     []string{"-1"},
		MetricsEndpoints: []string{"/metrics"},
		HealthEndpoints:  []string{"/health"},
	}
	inspectPod(t.Context(), httpClient, pod, podInfo, "127.0.0.1", conf, nil)

	assert.NotNil(t, podInfo.ObservabilityService)
	assert.False(t, podInfo.Ready)
	assert.Contains(t, podInfo.Reason, "Could not scrape health endpoint")
	assert.Contains(t, podInfo.Reason, "Could not scrape metrics endpoint")
}

func TestGetPodsWithInspectionFailure(t *testing.T) {
	pod1 := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "pod1",
			Namespace: "default",
			Labels:    map[string]string{"app": "test"},
		},
		Status: corev1.PodStatus{
			Phase: corev1.PodRunning,
			PodIP: "10.0.0.1",
			Conditions: []corev1.PodCondition{
				{
					Type:   corev1.PodReady,
					Status: corev1.ConditionTrue,
				},
			},
		},
	}
	pod2 := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "pod2",
			Namespace: "default",
			Labels:    map[string]string{"app": "test"},
		},
		Status: corev1.PodStatus{
			Phase: corev1.PodPending,
			PodIP: "10.0.0.2",
			Conditions: []corev1.PodCondition{
				{
					Type:   corev1.PodReady,
					Status: corev1.ConditionFalse,
				},
			},
		},
	}
	fakeClient, err := internal.NewFakeClient(pod1, pod2)
	require.NoError(t, err)

	conf := appObservabilityConf{
		HealthPorts:      []string{"-1"},
		MetricsPorts:     []string{"-1"},
		MetricsEndpoints: []string{"/metrics"},
		HealthEndpoints:  []string{"/health"},
	}
	podsInfo, err := getPods(http.Client{}, context.Background(), fakeClient, "default",
		map[string]string{"app": "test"}, conf, true, nil)

	assert.NoError(t, err)
	assert.Len(t, podsInfo, 2)
	assert.True(t, podsInfo[0].Ready)
	assert.Contains(t, podsInfo[0].Reason, "Could not scrape health endpoint")
	assert.Contains(t, podsInfo[0].Reason, "Could not scrape metrics endpoint")
	assert.False(t, podsInfo[1].Ready)
	assert.Equal(t, "", podsInfo[1].Reason)
	assert.Equal(t, "", podsInfo[1].Reason)
}

func TestGetPodsInspectsReadyPodsConcurrently(t *testing.T) {
	const podCount = 8
	t.Setenv("MAX_CONCURRENT_POD_INSPECTIONS", "3")

	var current, maxSeen atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/q/health" {
			w.WriteHeader(http.StatusOK)

			return
		}

		now := current.Add(1)
		defer current.Add(-1)

		for {
			seen := maxSeen.Load()
			if now <= seen || maxSeen.CompareAndSwap(seen, now) {
				break
			}
		}

		time.Sleep(100 * time.Millisecond)

		_, _ = w.Write([]byte(`{"status":"UP"}`))
	}))
	defer server.Close()

	host, port, err := net.SplitHostPort(strings.TrimPrefix(server.URL, "http://"))
	require.NoError(t, err)

	objs := make([]ctrl.Object, 0, podCount)
	for i := range podCount {
		objs = append(objs, &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      fmt.Sprintf("pod-%d", i),
				Namespace: "default",
				Labels:    map[string]string{"app": "test"},
			},
			Status: corev1.PodStatus{
				Phase:      corev1.PodRunning,
				PodIP:      host,
				Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
			},
		})
	}

	fakeClient, err := internal.NewFakeClient(objs...)
	require.NoError(t, err)

	conf := appObservabilityConf{
		HealthPorts:      []string{port},
		MetricsPorts:     []string{port},
		MetricsEndpoints: []string{"q/metrics"},
		HealthEndpoints:  []string{"q/health"},
	}

	podsInfo, err := getPods(*server.Client(), context.Background(), fakeClient, "default",
		map[string]string{"app": "test"}, conf, true, nil)
	require.NoError(t, err)
	require.Len(t, podsInfo, podCount)

	for i, podInfo := range podsInfo {
		// The order of the Pods is kept and each Pod gets its own result.
		assert.Equal(t, fmt.Sprintf("pod-%d", i), podInfo.Name)
		require.NotNil(t, podInfo.ObservabilityService)
		assert.Equal(t, "q/health", podInfo.ObservabilityService.HealthEndpoint)
		assert.Equal(t, "UP", podInfo.Runtime.Status)
	}

	assert.Greater(t, maxSeen.Load(), int32(1), "Pods must be scraped in parallel")
	assert.LessOrEqual(t, maxSeen.Load(), int32(3), "parallelism must be limited")
}

func TestGetPodsInspectionsAreSequentialWhenLimitIsOne(t *testing.T) {
	t.Setenv("MAX_CONCURRENT_POD_INSPECTIONS", "1")

	var current, maxSeen atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/q/health" {
			w.WriteHeader(http.StatusOK)

			return
		}

		now := current.Add(1)
		defer current.Add(-1)

		for {
			seen := maxSeen.Load()
			if now <= seen || maxSeen.CompareAndSwap(seen, now) {
				break
			}
		}

		time.Sleep(20 * time.Millisecond)

		_, _ = w.Write([]byte(`{"status":"UP"}`))
	}))
	defer server.Close()

	host, port, err := net.SplitHostPort(strings.TrimPrefix(server.URL, "http://"))
	require.NoError(t, err)

	objs := make([]ctrl.Object, 0, 3)
	for i := range 3 {
		objs = append(objs, &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: fmt.Sprintf("pod-%d", i), Namespace: "default", Labels: map[string]string{"app": "test"}},
			Status: corev1.PodStatus{
				Phase:      corev1.PodRunning,
				PodIP:      host,
				Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
			},
		})
	}

	fakeClient, err := internal.NewFakeClient(objs...)
	require.NoError(t, err)

	conf := appObservabilityConf{
		HealthPorts:      []string{port},
		MetricsPorts:     []string{port},
		MetricsEndpoints: []string{"q/metrics"},
		HealthEndpoints:  []string{"q/health"},
	}

	podsInfo, err := getPods(*server.Client(), context.Background(), fakeClient, "default",
		map[string]string{"app": "test"}, conf, true, nil)
	require.NoError(t, err)
	require.Len(t, podsInfo, 3)
	assert.Equal(t, int32(1), maxSeen.Load())
}

func TestGetPodsNoPodReturnsNil(t *testing.T) {
	fakeClient, err := internal.NewFakeClient()
	require.NoError(t, err)

	podsInfo, err := getPods(http.Client{}, context.Background(), fakeClient, "default",
		map[string]string{"app": "test"}, appObservabilityConf{}, true, nil)
	require.NoError(t, err)
	assert.Nil(t, podsInfo)
}

func TestSetUptimeMetricsOK(t *testing.T) {
	metricsPayload := `
# HELP process_cpu_usage The "recent cpu usage" for the Java Virtual Machine process
# TYPE process_cpu_usage gauge
process_cpu_usage 0.013952569169960474
# HELP jvm_memory_max_bytes The maximum amount of memory in bytes that can be used for memory management
# TYPE jvm_memory_max_bytes gauge
jvm_memory_max_bytes{area="heap",id="G1 Eden Space"} -1.0
jvm_memory_max_bytes{area="heap",id="G1 Old Gen"} 8.371830784E9
jvm_memory_max_bytes{area="heap",id="G1 Survivor Space"} -1.0
jvm_memory_max_bytes{area="nonheap",id="CodeHeap 'non-nmethods'"} 5840896.0
jvm_memory_max_bytes{area="nonheap",id="CodeHeap 'non-profiled nmethods'"} 1.22908672E8
jvm_memory_max_bytes{area="nonheap",id="CodeHeap 'profiled nmethods'"} 1.22908672E8
jvm_memory_max_bytes{area="nonheap",id="Compressed Class Space"} 1.073741824E9
jvm_memory_max_bytes{area="nonheap",id="Metaspace"} -1.0
# HELP jvm_memory_used_bytes The amount of used memory
# TYPE jvm_memory_used_bytes gauge
jvm_memory_used_bytes{area="heap",id="G1 Eden Space"} 1.2582912E7
jvm_memory_used_bytes{area="heap",id="G1 Old Gen"} 2.837832E7
jvm_memory_used_bytes{area="heap",id="G1 Survivor Space"} 2481872.0
jvm_memory_used_bytes{area="nonheap",id="CodeHeap 'non-nmethods'"} 1720320.0
jvm_memory_used_bytes{area="nonheap",id="CodeHeap 'non-profiled nmethods'"} 7263744.0
jvm_memory_used_bytes{area="nonheap",id="CodeHeap 'profiled nmethods'"} 1.8410368E7
jvm_memory_used_bytes{area="nonheap",id="Compressed Class Space"} 6795488.0
jvm_memory_used_bytes{area="nonheap",id="Metaspace"} 5.7801568E7
`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Contains(t, r.Header.Get("Accept"), "text/plain")

		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(metricsPayload))
	}))
	defer server.Close()

	podInfo := &v1alpha1.PodInfo{
		ObservabilityService: &v1alpha1.ObservabilityServiceInfo{},
	}

	host, portStr, err := net.SplitHostPort(strings.TrimPrefix(server.URL, "http://"))
	require.NoError(t, err)

	err = setMetrics(t.Context(), *server.Client(), podInfo, host,
		appObservabilityConf{MetricsPorts: []string{portStr}, MetricsEndpoints: []string{"/metrics"}})
	require.NoError(t, err)

	assert.Equal(t, "14", *podInfo.ProcessCPUUsed)
	assert.Equal(t, int64(float64(1.2582912e7)+float64(2.837832e7)+float64(2481872.0)), *podInfo.JVMMemoryUsed)
	assert.Equal(t, int64(float64(-1.0)+float64(8.371830784e9)+float64(-1.0)), *podInfo.JVMMemoryMax)
	assert.False(t, podInfo.HasMemoryPressure)
}

func TestMemoryPressure(t *testing.T) {
	metricsPayload := `
# HELP process_cpu_usage The "recent cpu usage" for the Java Virtual Machine process
# TYPE process_cpu_usage gauge
process_cpu_usage 0.013952569169960474
# HELP jvm_memory_max_bytes The maximum amount of memory in bytes that can be used for memory management
# TYPE jvm_memory_max_bytes gauge
jvm_memory_max_bytes{area="heap",id="G1 Eden Space"} 2.2582912E7
jvm_memory_max_bytes{area="heap",id="G1 Old Gen"} 2.837832E7
jvm_memory_max_bytes{area="heap",id="G1 Survivor Space"} 2481872.0
# HELP jvm_memory_used_bytes The amount of used memory
# TYPE jvm_memory_used_bytes gauge
jvm_memory_used_bytes{area="heap",id="G1 Eden Space"} 2.2582912E7
jvm_memory_used_bytes{area="heap",id="G1 Old Gen"} 2.837832E7
jvm_memory_used_bytes{area="heap",id="G1 Survivor Space"} 2081872.0
`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Contains(t, r.Header.Get("Accept"), "text/plain")

		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(metricsPayload))
	}))
	defer server.Close()

	podInfo := &v1alpha1.PodInfo{
		ObservabilityService: &v1alpha1.ObservabilityServiceInfo{},
	}

	host, portStr, err := net.SplitHostPort(strings.TrimPrefix(server.URL, "http://"))
	require.NoError(t, err)

	err = setMetrics(t.Context(), *server.Client(), podInfo, host,
		appObservabilityConf{MetricsPorts: []string{portStr}, MetricsEndpoints: []string{"/metrics"}})
	require.NoError(t, err)

	assert.True(t, podInfo.HasMemoryPressure)
}

func TestCPUPressure(t *testing.T) {
	metricsPayload := `
# HELP process_cpu_usage The "recent cpu usage" for the Java Virtual Machine process
# TYPE process_cpu_usage gauge
process_cpu_usage 0.1
`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Contains(t, r.Header.Get("Accept"), "text/plain")

		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(metricsPayload))
	}))
	defer server.Close()

	podInfo := &v1alpha1.PodInfo{
		ObservabilityService: &v1alpha1.ObservabilityServiceInfo{},
	}

	host, portStr, err := net.SplitHostPort(strings.TrimPrefix(server.URL, "http://"))
	require.NoError(t, err)

	err = setMetrics(t.Context(), *server.Client(), podInfo, host,
		appObservabilityConf{MetricsPorts: []string{portStr}, MetricsEndpoints: []string{"/metrics"}})
	require.NoError(t, err)
	// value is in millicores
	err = setCPUPressure(podInfo, ptr.To("500"))
	require.NoError(t, err)

	assert.Equal(t, "500", *podInfo.ProcessCPUMax)
	assert.Equal(t, "100", *podInfo.ProcessCPUUsed)
	// 0.1 equals 100 millicores
	assert.False(t, podInfo.HasCPUPressure)

	err = setCPUPressure(podInfo, ptr.To("110"))
	require.NoError(t, err)

	assert.Equal(t, "110", *podInfo.ProcessCPUMax)
	assert.Equal(t, "100", *podInfo.ProcessCPUUsed)
	assert.True(t, podInfo.HasCPUPressure)
}

func TestCPUPressureNoMax(t *testing.T) {
	podInfo := &v1alpha1.PodInfo{
		ObservabilityService: &v1alpha1.ObservabilityServiceInfo{},
	}
	// empty value
	err := setCPUPressure(podInfo, ptr.To(""))
	require.NoError(t, err)
	assert.False(t, podInfo.HasCPUPressure)
}

func TestGetAppObservabilityConf(t *testing.T) {
	tests := []struct {
		name string
		cmon *v1alpha1.CamelMonitor

		wantHealthPort      []string
		wantMetricsPort     []string
		wantMetricsEndpoint []string
		wantHealthEndpoint  []string
	}{
		{
			name:                "no pods",
			cmon:                &v1alpha1.CamelMonitor{},
			wantHealthPort:      platform.DefaultObservabilityPorts,
			wantMetricsPort:     platform.DefaultObservabilityPorts,
			wantMetricsEndpoint: platform.DefaultObservabilityMetrics,
			wantHealthEndpoint:  platform.DefaultObservabilityHealth,
		},
		{
			name: "pod exists but observability service is nil",
			cmon: &v1alpha1.CamelMonitor{
				Status: v1alpha1.CamelMonitorStatus{
					Pods: []v1alpha1.PodInfo{
						{
							ObservabilityService: nil,
						},
					},
				},
			},
			wantHealthPort:      platform.DefaultObservabilityPorts,
			wantMetricsPort:     platform.DefaultObservabilityPorts,
			wantMetricsEndpoint: platform.DefaultObservabilityMetrics,
			wantHealthEndpoint:  platform.DefaultObservabilityHealth,
		},
		{
			name: "existing observability configuration is reused",
			cmon: &v1alpha1.CamelMonitor{
				Status: v1alpha1.CamelMonitorStatus{
					Pods: []v1alpha1.PodInfo{
						{
							ObservabilityService: &v1alpha1.ObservabilityServiceInfo{
								HealthPort:      "8080",
								MetricsPort:     "9090",
								MetricsEndpoint: "/custom/metrics",
								HealthEndpoint:  "/custom/health",
							},
						},
					},
				},
			},
			wantHealthPort:      []string{"8080"},
			wantMetricsPort:     []string{"9090"},
			wantMetricsEndpoint: []string{"/custom/metrics"},
			wantHealthEndpoint:  []string{"/custom/health"},
		},
		{
			name: "existing configuration is overridden by app annotations",
			cmon: &v1alpha1.CamelMonitor{
				ObjectMeta: metav1.ObjectMeta{
					Annotations: map[string]string{
						v1alpha1.MonitorObservabilityServicesHealthPorts:     "1234",
						v1alpha1.MonitorObservabilityServicesMetricsPorts:    "4321",
						v1alpha1.MonitorObservabilityServicesHealthEndpoint:  "/my-app-health",
						v1alpha1.MonitorObservabilityServicesMetricsEndpoint: "/my-app-metrics",
					},
				},
				Status: v1alpha1.CamelMonitorStatus{
					Pods: []v1alpha1.PodInfo{
						{
							ObservabilityService: &v1alpha1.ObservabilityServiceInfo{
								HealthPort:      "8080",
								MetricsPort:     "9090",
								MetricsEndpoint: "/status/metrics",
								HealthEndpoint:  "/health",
							},
						},
					},
				},
			},
			wantHealthPort:      []string{"1234"},
			wantMetricsPort:     []string{"4321"},
			wantMetricsEndpoint: []string{"/my-app-metrics"},
			wantHealthEndpoint:  []string{"/my-app-health"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := GetAppObservabilityConf(tt.cmon)

			assert.Equal(t, tt.wantHealthPort, got.HealthPorts)
			assert.Equal(t, tt.wantMetricsPort, got.MetricsPorts)
			assert.Equal(t, tt.wantMetricsEndpoint, got.MetricsEndpoints)
			assert.Equal(t, tt.wantHealthEndpoint, got.HealthEndpoints)
		})
	}
}

func TestMetricsAlternativePort(t *testing.T) {
	metricsPayload := `
# HELP process_cpu_usage The "recent cpu usage" for the Java Virtual Machine process
# TYPE process_cpu_usage gauge
process_cpu_usage 0.1
`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Contains(t, r.Header.Get("Accept"), "text/plain")

		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(metricsPayload))
	}))
	defer server.Close()

	podInfo := &v1alpha1.PodInfo{
		ObservabilityService: &v1alpha1.ObservabilityServiceInfo{},
	}

	host, portStr, err := net.SplitHostPort(strings.TrimPrefix(server.URL, "http://"))
	require.NoError(t, err)

	// This call points to a non existing port, it must fail
	err = setMetrics(t.Context(), *server.Client(), podInfo, host,
		appObservabilityConf{MetricsPorts: []string{"1234"}, MetricsEndpoints: []string{"/metrics"}})
	require.Error(t, err)
	assert.Equal(t, "no valid metrics endpoint found", err.Error())

	// This call points to a non existing port and an existing port, it must succeed
	err = setMetrics(t.Context(), *server.Client(), podInfo, host,
		appObservabilityConf{MetricsPorts: []string{"1234", portStr}, MetricsEndpoints: []string{"/metrics"}})
	require.NoError(t, err)
}

func TestHealthAlternativePort(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/q/live":
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`{"status":"Healthy"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"status":"404 Not Found"}`))
		}
	}))
	defer server.Close()

	podInfo := &v1alpha1.PodInfo{
		ObservabilityService: &v1alpha1.ObservabilityServiceInfo{},
	}

	host, portStr, err := net.SplitHostPort(strings.TrimPrefix(server.URL, "http://"))
	require.NoError(t, err)

	// This call points to a non existing port, it must fail
	err = setHealth(t.Context(), *server.Client(), podInfo, host,
		appObservabilityConf{HealthPorts: []string{"1234"}, HealthEndpoints: []string{"q/live"}})
	require.Error(t, err)
	assert.Equal(t, "no valid health endpoint found", err.Error())

	// This call points to a non existing port and an existing port, it must succeed
	err = setHealth(t.Context(), *server.Client(), podInfo, host,
		appObservabilityConf{HealthPorts: []string{"1234", portStr}, HealthEndpoints: []string{"q/live"}})
	require.NoError(t, err)
}

func TestFilePressure(t *testing.T) {
	// Missing metrics (e.g. Camel Main before 4.24.0): fields stay nil, no pressure
	podInfo := &v1alpha1.PodInfo{}
	setFilePressure(nil, podInfo, appObservabilityConf{})
	assert.Nil(t, podInfo.ProcessFilesOpen)
	assert.Nil(t, podInfo.ProcessFilesMax)
	assert.False(t, podInfo.HasFilePressure)

	// Below 90% threshold
	metricsOK, err := parseMetrics(strings.NewReader(`
# HELP process_files_max_files The maximum file descriptor count
# TYPE process_files_max_files gauge
process_files_max_files 1000.0
# HELP process_files_open_files The open file descriptor count
# TYPE process_files_open_files gauge
process_files_open_files 150.0
`))
	require.NoError(t, err)

	podOK := &v1alpha1.PodInfo{}
	setFilePressure(metricsOK, podOK, appObservabilityConf{})
	assert.Equal(t, ptr.To(int64(150)), podOK.ProcessFilesOpen)
	assert.Equal(t, ptr.To(int64(1000)), podOK.ProcessFilesMax)
	assert.False(t, podOK.HasFilePressure)

	// At or above 90% threshold
	metricsPressure, err := parseMetrics(strings.NewReader(`
# HELP process_files_max_files The maximum file descriptor count
# TYPE process_files_max_files gauge
process_files_max_files 1000.0
# HELP process_files_open_files The open file descriptor count
# TYPE process_files_open_files gauge
process_files_open_files 920.0
`))
	require.NoError(t, err)

	podPressure := &v1alpha1.PodInfo{}
	setFilePressure(metricsPressure, podPressure, appObservabilityConf{})
	assert.Equal(t, ptr.To(int64(920)), podPressure.ProcessFilesOpen)
	assert.Equal(t, ptr.To(int64(1000)), podPressure.ProcessFilesMax)
	assert.True(t, podPressure.HasFilePressure)
}
