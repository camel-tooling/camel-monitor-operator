---
title: Bridging OpenTelemetry Traces with OTel-based Operators
authors:
  - "@ansh0014"
creation-date: 2026-12-22
last-updated: 2026-12-22
status: draft
see-also: []
replaces: []
superseded-by: []
---

# Design Document: Bridging OpenTelemetry Traces with OTel-based Operators

## 1. Top-Level Overview

Evaluate if and how the Camel Monitor Operator and the `CamelMonitor` CR can act as a bridge between monitored Apache Camel applications and cloud-native **OpenTelemetry (OTel)** Kubernetes operators (primarily the CNCF **OpenTelemetry Operator**, plus tracing backends such as **Grafana Tempo** and **Jaeger**), following the same non-intrusive bridge pattern already used for Prometheus (`PodMonitor`) and Grafana (`GrafanaDashboard`).

### Key Architectural Principles

1. **Non-Intrusive Integration (No Workload Mutation or Shared-CR Ownership)**: Unlike Prometheus (pull-based scraping), OTel tracing is push-based (OTLP gRPC `:4317` / HTTP `:4318`). `camel-monitor-operator` should neither patch user `Deployment` / `CronJob` Pod templates (avoiding rolling restarts, write RBAC on workloads, and GitOps drift) nor create OTel Operator `Instrumentation` CRs (which are typically shared across multiple workloads and managed at namespace/platform level).
2. **Runtime-Agnostic Behavior Across Quarkus, Spring Boot, and Main**: Any tracing status or condition reported on `CamelMonitor` must work reliably across all supported Camel runtimes — including Quarkus (`quarkus-opentelemetry`), which does not use a Java agent or `Instrumentation` CR and configures OTLP mostly via `application.properties`.
3. **Collector-First Cloud-Native Pipeline**: Applications should export OTLP to an in-cluster `OpenTelemetryCollector`, delegating Kubernetes metadata enrichment (`k8sattributes`), batching, memory limiting, and tail-based sampling to the Collector.
4. **Leverage Existing Bridges First**: Prioritize integrations that work uniformly across all runtimes today (Grafana trace datasource correlation and `OpenTelemetryCollector` `TargetAllocator` reusing existing `PodMonitor` CRs), while identifying upstream prerequisites in Apache Camel for reliable tracing status reporting.

---

## 2. Bridging Possibilities & Runtime Investigation

### Summary of Evaluated Options

| Option | Target CR / Mechanism | Assessment | Rationale |
| --- | --- | --- | --- |
| **1. Grafana Trace Correlation** | `grafana.integreatly.org/v1beta1` `GrafanaDashboard` | **Recommended (Near-term)** | Works uniformly for Quarkus, Spring Boot, and Main today. Enriches the generated `GrafanaDashboard` with Tempo/Jaeger trace links (and exemplars where supported) filtered by `service.name` and `k8s.namespace.name`. |
| **2. Metrics Bridge via `TargetAllocator`** | `OpenTelemetryCollector` + existing `PodMonitor` | **Recommended (Near-term)** | Works today with zero new CRDs. `OpenTelemetryCollector` with `TargetAllocator` natively scrapes Prometheus `PodMonitor` CRs by aligning `PROMETHEUS_LABEL` with `podMonitorSelector`. |
| **3. Runtime-Agnostic Tracing Status** | Upstream `camel-observability-services` signal → `CamelMonitor.Status` | **Recommended (Future, requires upstream Camel support)** | Exposing a lightweight tracing signal from the app itself (e.g., via `app_info` or `/observe/metrics`, similar to `process_files_*` in `apache/camel#30929`) enables reliable `CamelMonitor` tracing status across Quarkus, Spring Boot, and Main. |
| **4. Pod-Only Annotation / Env Scanning** | `CamelMonitor.Status` condition from Pod spec + `Instrumentation` lookup | **Not Recommended** | Works for non-Quarkus apps using `instrumentation.opentelemetry.io/inject-java`, but leaves a blind spot for Quarkus apps whose `quarkus.otel.*` settings live in `application.properties`. A condition that only covers non-Quarkus apps is misleading. |
| **5. Reconciling OTel `Instrumentation` CR** | `opentelemetry.io/v1alpha1` `Instrumentation` | **Not Recommended** | `Instrumentation` CRs are typically shared across multiple workloads rather than owned 1:1 by a `CamelMonitor`, overcomplicating lifecycle and configuration management. Also does not apply to Quarkus apps. |
| **6. Mutating User Workloads** | Patching `Deployment` / `CronJob` Pod templates | **Not Recommended** | Triggers rolling restarts, requires write RBAC on user workloads, conflicts with GitOps (Argo CD / Flux), and risks injecting `opentelemetry-javaagent` onto Quarkus or `camel-opentelemetry2` apps. |

### Runtime Investigation Findings (Quarkus & Camel Observability)

To verify whether a runtime-agnostic tracing signal is already available for scraping today, we inspected `quarkusio/quarkus` (`extensions/opentelemetry`), `apache/camel-quarkus` (`extensions/observability-services`), and live `/observe/metrics` output from `sample-db-app-quarkus`:

- **`quarkus-opentelemetry`** does not register any metrics into Micrometer's `MeterRegistry` and does not expose a MicroProfile `HealthCheck`. Nothing OTel-related appears on `/q/metrics`, `/observe/metrics`, or `/observe/health`.
- **OTel Java SDK self-telemetry** (e.g., `otel.sdk.processor.span.queue.size`, `otel.sdk.processor.span.processed`) is emitted through the OTel `MeterProvider` (OTLP push), not Micrometer's Prometheus scrape endpoint.
- **`camel-observability-services`** (`app_info` and `/observe/health`) currently reports runtime provider and version metadata, but does not expose whether tracing is active or which OTLP endpoint is configured.

Consequently, reliable tracing detection across Quarkus, Spring Boot, and Main requires exposing a small, standardized signal upstream in Apache Camel (`camel-observability-services`) rather than inferring it solely from Kubernetes Pod annotations.

### Illustrative Configuration Examples (Recommended Near-Term Bridges)

**Grafana trace datasource correlation** (operator-level env var, mirroring `GRAFANA_DATASOURCE`):

```yaml
env:
  - name: CREATE_GRAFANA_DASHBOARD
    value: "true"
  - name: GRAFANA_DATASOURCE
    value: "prometheus"
  - name: GRAFANA_TRACE_DATASOURCE
    value: "tempo"
```

**Reusing existing `PodMonitor` CRs with `OpenTelemetryCollector` `TargetAllocator`:**

```yaml
apiVersion: opentelemetry.io/v1beta1
kind: OpenTelemetryCollector
metadata:
  name: otel-collector
  namespace: observability
spec:
  targetAllocator:
    enabled: true
    prometheusCR:
      enabled: true
      podMonitorSelector:
        matchLabels:
          camel.apache.org/prometheus: camel-monitor-operator
```

**Future `CamelMonitor` tracing status (once an upstream `camel-observability-services` signal is available):**

```yaml
apiVersion: camel.apache.org/v1alpha1
kind: CamelMonitor
metadata:
  name: sample-camel-app
  namespace: default
spec: {}
status:
  phase: Running
  replicas: 1
  conditions:
    - type: OpenTelemetryTracing
      status: "True"
      reason: OTelTracingEnabled
      message: "Tracing active (endpoint=http://otel-collector.observability.svc.cluster.local:4317, service.name=sample-camel-app)"
```

---

## 3. Recommended Phased Roadmap

1. **Phase 1 — Near-Term Bridges (Works Across All Runtimes Today)**:
   - **Grafana Dashboard Trace Correlation**: Add an optional `GRAFANA_TRACE_DATASOURCE` configuration so generated `GrafanaDashboard` resources include trace exploration links / panels filtered by `service.name` and `k8s.namespace.name`.
   - **`OpenTelemetryCollector` `TargetAllocator` Documentation**: Document and validate how OTel-only clusters can reuse `camel-monitor-operator`'s existing `PodMonitor` CRs via `TargetAllocator`.
2. **Phase 2 — Upstream Camel Signal & Uniform Tracing Status**:
   - Propose a lightweight runtime-agnostic tracing signal in `camel-observability-services` (e.g., on `app_info` or `/observe/metrics`, similar to `apache/camel#30929`) indicating whether OTel tracing is active and the configured OTLP endpoint/service name.
   - Once available across Quarkus, Spring Boot, and Main, scrape that signal in `camel-monitor-operator` to populate a reliable `OpenTelemetryTracing` condition on `CamelMonitor.Status`.

---

## 4. Impact on the UI Plugin (Camel Dashboard / Console)

1. **Trace Explorer Deep-Links (Phase 1)**: When a Grafana / tracing backend URL is configured, provide a direct link from each Camel application view to its traces filtered by `service.name` and `k8s.namespace.name`.
2. **Tracing Status Badge (Phase 2)**: Once a runtime-agnostic tracing signal is available across all runtimes, display tracing status and target OTLP endpoint directly from `CamelMonitor.Status`.

---

## 5. Modules Subject to Change

- **`pkg/platform/`**
  - [`operator.go`](pkg/platform/operator.go): Add optional `GRAFANA_TRACE_DATASOURCE` env var constant and getter (Phase 1).
- **`pkg/controller/camel_monitor/`**
  - [`grafana.go`](pkg/controller/camel_monitor/grafana.go): Attach optional trace datasource links/panels to generated `GrafanaDashboard` JSON (Phase 1).
  - [`monitor.go`](pkg/controller/camel_monitor/monitor.go) & `pkg/util/prometheus/`: Scrape upstream tracing signal and set `OpenTelemetryTracing` condition once available in `camel-observability-services` (Phase 2).
- **`pkg/apis/camel/v1alpha1/`**
  - [`camel_monitor_types_support.go`](pkg/apis/camel/v1alpha1/camel_monitor_types_support.go): Add `ConditionTypeOpenTelemetryTracing` constant (Phase 2).
- **`docs/` & `helm/camel-monitor/`**
  - Document `OpenTelemetryCollector` `TargetAllocator` integration with existing `PodMonitor` CRs and expose `GRAFANA_TRACE_DATASOURCE` in Helm `values.yaml` / deployment template (Phase 1).
