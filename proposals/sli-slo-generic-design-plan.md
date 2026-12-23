---
title: Generic SLIs and user SLOs
authors:
  - "@squakez"
creation-date: 2026-12-22
last-updated: 2026-12-22
status: draft
see-also: []
replaces: []
superseded-by: []
---

# Design Document: Generic SLI and Configurable SLO for Camel Monitor Operator

## 1. Top-Level Overview

Refactor the Camel Monitor Operator to introduce a minimal, generic Service Level Indicator (SLI) collection framework and externalized Service Level Objective (SLO) evaluation engine configured strictly via Operator Deployment environment variables and application annotations.

### Key Architectural Principles
1. **Generic, Minimal SLI Model**: Replace hardcoded status SLI structs with a clean array of generic SLIs (`status.slis[]`) containing only essential fields (`name`, `displayName`, `value`, `unit`, `status`, `objective`). SLIs are always measured and reported regardless of whether an SLO is set.
2. **Delta Calculations Decoupled from SLIs**: Telemetry counters (`Total`, `Failed`) remain in `status.runtimeSummary.exchange` and elapsed duration is inferred from `status.lastMonitoredTime`. SLIs remain lightweight and stateless.
3. **External-Only SLO Configuration**: SLOs are configured strictly via Operator Deployment environment variable (`SLO_CONFIG` JSON) and overridden per-workload via annotations (`camel.apache.org/slos` JSON). CamelMonitor CR `Spec` remains unchanged.
4. **Automated SLO Evaluation & Breach Conditions**: Evaluate observed SLI values against configured SLO targets on each polling cycle, reporting evaluation statuses per SLI in `status.slis[]` and setting a `SLOBreached` condition in `status.conditions[]`.

---

## 2. API & CR Representation

### Go Types Definition (`pkg/apis/camel/v1alpha1/camel_monitor_types.go`)

```go
type SLIEvaluationStatus string

const (
	SLIEvaluationStatusMet         SLIEvaluationStatus = "Met"
	SLIEvaluationStatusWarning     SLIEvaluationStatus = "Warning"
	SLIEvaluationStatusBreached    SLIEvaluationStatus = "Breached"
	SLIEvaluationStatusNoObjective SLIEvaluationStatus = "NoObjective"
	SLIEvaluationStatusPending     SLIEvaluationStatus = "Pending"
)

type SLIStatus struct {
	Name        string              `json:"name"`
	DisplayName string              `json:"displayName,omitempty"`
	Value       string              `json:"value"`
	Unit        string              `json:"unit,omitempty"`
	Status      SLIEvaluationStatus `json:"status"`
	Objective   string              `json:"objective,omitempty"`
}

type CamelMonitorStatus struct {
	Phase             CamelMonitorPhase   `json:"phase,omitempty"`
	Image             string              `json:"image,omitempty"`
	Pods              []PodInfo           `json:"pods,omitempty"`
	Replicas          *int32              `json:"replicas,omitempty"`
	RuntimeSummary    *RuntimeInfo        `json:"runtimeSummary,omitempty"`
	SLIs              []SLIStatus         `json:"slis,omitempty"`
	Conditions        []metav1.Condition  `json:"conditions,omitempty"`
	LastMonitoredTime *metav1.Time        `json:"lastMonitoredTime,omitempty"`
}
```

### JSON SLO Configuration Schema (Env Var & Annotation)

```json
[
  {
    "name": "exchange-success-objective",
    "sliName": "exchange-success-rate",
    "comparator": "gte",
    "target": "95.00",
    "warningTarget": "98.00"
  },
  {
    "name": "exchange-deviation-objective",
    "sliName": "exchange-average-deviation",
    "comparator": "lte",
    "target": "50.00",
    "warningTarget": "25.00"
  }
]
```

### Final CR Representation Example

```yaml
apiVersion: camel.apache.org/v1alpha1
kind: CamelMonitor
metadata:
  name: sample-camel-app
  namespace: default
  annotations:
    camel.apache.org/slos: |
      [
        {"name": "high-success-rate", "sliName": "exchange-success-rate", "comparator": "gte", "target": "95.00"}
      ]
spec: {}
status:
  phase: Running
  image: quay.io/camel/sample-app:1.0.0
  replicas: 1
  runtimeSummary:
    runtimeProvider: quarkus
    runtimeVersion: 3.15.0
    camelVersion: 4.8.0
    exchange:
      total: 10540
      succeeded: 10480
      failed: 60
  slis:
    - name: exchange-success-rate
      displayName: Exchange Success Rate
      value: "99.43"
      unit: "%"
      status: Met
      objective: ">= 95.00%"
    - name: exchange-average-deviation
      displayName: Exchange Average Deviation
      value: "12.50"
      unit: "%"
      status: NoObjective
  conditions:
    - type: SLOBreached
      status: "False"
      reason: "AllSLOsMet"
      message: "All configured SLOs are met"
      lastTransitionTime: "2025-05-18T10:15:00Z"
  lastMonitoredTime: "2025-05-18T10:15:00Z"
```

---

## 3. Impact on the UI Plugin (Camel Dashboard / Console)

The transition from dedicated status fields to a generic SLI/SLO model simplifies and future-proofs the frontend/UI plugin:

1. **Dynamic SLI Card/Table Rendering**:
   - Instead of hardcoding widgets for specific fields (`status.sliExchangeSuccessRate`, `status.sliExchangeAverageDeviation`), the UI iterates over `status.slis[]` dynamically.
   - Each SLI is rendered with its `displayName` (or `name`), formatted `value` + `unit`, and a status badge mapped to `status` (`Met` [green], `Warning` [yellow], `Breached` [red], `NoObjective` [gray], `Pending` [blue]).
2. **Objective Target Display**:
   - The UI directly presents the target `objective` (e.g., `>= 95.00%`) next to the measured value without needing hardcoded threshold rules in the frontend.
3. **SLO Breach Alerting & Badges**:
   - The UI checks the `SLOBreached` condition in `status.conditions` (or SLIs with `Breached` status) to raise triage banners and status indicators at the top-level application view.
4. **Zero-Code Onboarding of New SLIs**:
   - Any new SLIs introduced by the operator in the future (e.g., latency, JVM memory utilization) will be automatically rendered by the UI without requiring frontend releases.

---

## 4. Modules Subject to Change

The following packages and components are the primary touchpoints for implementation:

- **`pkg/apis/camel/v1alpha1/`**
  - [`camel_monitor_types.go`](pkg/apis/camel/v1alpha1/camel_monitor_types.go:1): Add `SLIStatus` and `SLIEvaluationStatus` types; update `CamelMonitorStatus` with `SLIs []SLIStatus`; replace legacy SLI fields.
  - [`camel_monitor_types_support.go`](pkg/apis/camel/v1alpha1/camel_monitor_types_support.go:1): Add annotation key constant (`camel.apache.org/slos`), condition type (`ConditionTypeSLOBreached`), and condition helper methods.
  - `pkg/resources/config/crd/bases/`: Updated CRD YAML artifacts.

- **`pkg/platform/`**
  - [`operator.go`](pkg/platform/operator.go:1): Define `SLO_CONFIG` environment variable constant and retrieval function.

- **`pkg/controller/camel_monitor/`**
  - [`monitor.go`](pkg/controller/camel_monitor/monitor.go:1): Refactor SLI calculation and status populating logic to emit generic `SLIStatus` instances and evaluate them against resolved SLO configurations.
  - New modular subpackage/files (e.g., `pkg/controller/camel_monitor/sli` or internal helpers) for SLI computation providers, SLO parser, and comparator evaluators.

- **`pkg/controller/synthetic/`**
  - [`synthetic_support.go`](pkg/controller/synthetic/synthetic_support.go:1): Integrate `SLOBreached` condition evaluation into monitoring condition reconciliation flow.

- **`helm/camel-monitor/`**
  - `values.yaml` & `templates/operator-deployment.yaml`: Add support for default `SLO_CONFIG` environment variable.
