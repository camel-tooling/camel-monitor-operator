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

Evaluate how the Camel Monitor Operator and the `CamelMonitor` CR can act as a bridge between monitored Apache Camel applications and cloud-native **OpenTelemetry (OTel)** Kubernetes operators (primarily the CNCF **OpenTelemetry Operator**, plus tracing backends such as **Grafana Tempo** and **Jaeger**), following the same non-intrusive bridge pattern already used for Prometheus (`PodMonitor`) and Grafana (`GrafanaDashboard`).

### Key Architectural Principles

1. **Non-Intrusive CR Bridge (No Forced Workload Mutation)**: Unlike Prometheus (pull-based scraping), OTel tracing is push-based (OTLP gRPC `:4317` / HTTP `:4318`). `camel-monitor-operator` should bridge via OTel CRs (`Instrumentation`, `OpenTelemetryCollector` discovery) and `CamelMonitor.Status` rather than patching user `Deployment` / `CronJob` Pod templates (which would cause rolling restarts, require write RBAC on workloads, and conflict with GitOps tools like Argo CD / Flux).
2. **Respect Native Camel OTel vs. Zero-Code Java Agent**: Distinguish workloads that already emit Camel-native traces (`camel-opentelemetry2`, `camel-observability-services`, `quarkus-opentelemetry`) from uninstrumented JVM workloads that benefit from the OTel Operator's Java agent (`Instrumentation` CR). Never blindly inject `opentelemetry-javaagent` onto Quarkus or `camel-opentelemetry2` apps.
3. **Collector-First Cloud-Native Pipeline**: Route traces through an in-cluster `OpenTelemetryCollector` rather than directly to external backends, delegating Kubernetes metadata enrichment (`k8sattributes`), batching, memory limiting, and tail-based sampling to the Collector.
4. **Opt-In Feature Flags & CRD Discovery**: Mirror existing Prometheus and Grafana integrations — auto-discover `opentelemetry.io` CRDs at startup and gate active CR reconciliation behind operator environment variables and per-app / namespace annotations.

---

## 2. Bridging Possibilities & CR Representation

### Summary of Possibilities

| Possibility | OTel / Ecosystem CR | Operator Action | End-User Experience |
| --- | --- | --- | --- |
| **1. OTel Discovery & Status** | `OpenTelemetryCollector`, `Instrumentation` (read-only) | Detect OTel CRDs and inspect Pod OTLP env vars / injection annotations; report tracing state on `CamelMonitor.Status`. | Users immediately see which Camel apps have tracing active, their `service.name`, OTLP endpoint, and mode (`native` vs. `agent`). |
| **2. Reconcile `Instrumentation` CR** | `opentelemetry.io/v1alpha1` `Instrumentation` | Opt-in (`CREATE_OTEL_INSTRUMENTATION=true`). Discover cluster `OpenTelemetryCollector` via label selector and reconcile an `Instrumentation` CR pointing to it. | Users opt JVM Camel workloads into zero-code tracing by adding `instrumentation.opentelemetry.io/inject-java: "<name>"` without managing collector URLs or `Instrumentation` manifests. |
| **3. Grafana Trace Correlation** | `grafana.integreatly.org/v1beta1` `GrafanaDashboard` | When a trace datasource (e.g., Tempo / Jaeger) is configured, enrich the generated `GrafanaDashboard` with trace links / panels filtered by `service.name` and `k8s.namespace.name`. | Users jump directly from Camel metrics spikes or exchange failures in Grafana to matching distributed traces. |
| **4. Metrics Bridge via `TargetAllocator`** | `OpenTelemetryCollector` + existing `PodMonitor` | No new CRD needed; align `PROMETHEUS_LABEL` with the Collector's `podMonitorSelector`. | OTel-only clusters can scrape Camel metrics through `OpenTelemetryCollector` without running a full Prometheus server. |

### Operator & Application Configuration Example (Illustrative)

Operator-level env vars (following the Prometheus / Grafana pattern):

```yaml
env:
  - name: CREATE_OTEL_INSTRUMENTATION
    value: "true"
  - name: OTEL_COLLECTOR_LABEL
    value: "camel.apache.org/otel=camel-monitor-operator"
  - name: GRAFANA_TRACE_DATASOURCE
    value: "tempo"
```

### Reconciled OTel `Instrumentation` CR Example (Bridge Output)

```yaml
apiVersion: opentelemetry.io/v1alpha1
kind: Instrumentation
metadata:
  name: sample-camel-app
  namespace: default
  ownerReferences:
    - apiVersion: camel.apache.org/v1alpha1
      kind: CamelMonitor
      name: sample-camel-app
spec:
  exporter:
    endpoint: http://otel-collector.observability.svc.cluster.local:4317
  propagators:
    - tracecontext
    - baggage
  sampler:
    type: parentbased_traceidratio
    argument: "0.2"
  java:
    image: ghcr.io/open-telemetry/opentelemetry-operator/autoinstrumentation-java:2.11.0
```

### Illustrative `CamelMonitor` CR Representation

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
      reason: OTelConfigured
      message: "Tracing active (native OTLP -> http://otel-collector.observability.svc.cluster.local:4317, service.name=sample-camel-app)"
    - type: OpenTelemetryInstrumentation
      status: "True"
      reason: InstrumentationAdded
      message: "Created an Instrumentation CR with the same name as this CamelMonitor"
```

---

## 3. Recommended Phased Roadmap

To land value incrementally while keeping the design aligned with OTel best practices:

1. **Phase 1 — Discovery & Status Visibility**: Detect `opentelemetry.io` CRDs at startup, inspect monitored Pods for standard OTel env vars (`OTEL_EXPORTER_OTLP_ENDPOINT`, `OTEL_SERVICE_NAME`, `OTEL_TRACES_EXPORTER`, `JAVA_TOOL_OPTIONS`) and injection annotations (`instrumentation.opentelemetry.io/inject-java`), and expose an `OpenTelemetryTracing` condition on `CamelMonitor.Status`.
2. **Phase 2 — Grafana Dashboard Trace Correlation**: Extend `GrafanaDashboard` generation with optional Tempo/Jaeger trace links (and exemplars where supported) scoped to the Camel application's `service.name` and namespace.
3. **Phase 3 — Opt-In `Instrumentation` CR Bridge**: Reconcile an `opentelemetry.io/v1alpha1` `Instrumentation` CR wired to a label-selected `OpenTelemetryCollector`, and document `TargetAllocator` + `PodMonitor` usage for OTel-native metrics scraping.

---

## 4. Impact on the UI Plugin (Camel Dashboard / Console)

Surfacing OTel tracing signals on `CamelMonitor.Status` enables straightforward UI enhancements:

1. **Tracing Status Badge**: Display whether distributed tracing is active (`native` vs. `agent` vs. `disabled`) directly from the `OpenTelemetryTracing` condition.
2. **Trace Explorer Deep-Links**: When a tracing backend / Grafana URL is configured, provide a one-click link from each Camel application row to its traces filtered by `service.name` and `k8s.namespace.name`.
3. **Pipeline Diagnostics**: Highlight misconfigurations (e.g., `instrumentation.opentelemetry.io/inject-java` set on a workload when no `OpenTelemetryCollector` or `Instrumentation` CR exists in the cluster).

---

## 5. Modules Subject to Change

Once specific phases are selected as concrete requirements, the primary touchpoints would be:

- **`pkg/apis/camel/v1alpha1/`**
  - [`camel_monitor_types_support.go`](pkg/apis/camel/v1alpha1/camel_monitor_types_support.go): Add condition constants (e.g., `ConditionTypeOpenTelemetryTracing`, `ConditionTypeOpenTelemetryInstrumentation`) and any OTel-related annotation keys.
- **`pkg/platform/`**
  - [`operator.go`](pkg/platform/operator.go): Add opt-in env var constants and getters (`CREATE_OTEL_INSTRUMENTATION`, `OTEL_COLLECTOR_LABEL`, `GRAFANA_TRACE_DATASOURCE`).
- **`pkg/controller/camel_monitor/`**
  - `otel.go` *(new)*: CRD discovery (`otelCRDExists`), `OpenTelemetryCollector` lookup, Pod OTel config inspection, and optional `Instrumentation` CR reconciliation (mirroring [`prometheus.go`](pkg/controller/camel_monitor/prometheus.go) and [`grafana.go`](pkg/controller/camel_monitor/grafana.go)).
  - [`monitor.go`](pkg/controller/camel_monitor/monitor.go) & [`grafana.go`](pkg/controller/camel_monitor/grafana.go): Invoke OTel inspection/reconciliation during monitoring cycles and attach trace datasource links to generated Grafana dashboards.
- **`pkg/resources/config/rbac/` & `helm/camel-monitor/`**
  - Optional RBAC rules for `opentelemetry.io` (`opentelemetrycollectors`, `instrumentations`) and Helm `values.yaml` / deployment env var wiring.
