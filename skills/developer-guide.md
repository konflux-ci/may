---
name: developer-guide
description: >
  Use when an agent needs MAY's architecture and entry points, needs to trace a
  Pod → Claim → Runner → Host flow, is adding or changing a driver, or is debugging
  a stuck Claim, Runner, or Host.
---

# MAY Developer Guide

## Overview

Architecture and orientation for the MAY codebase, as of konflux-ci/may#238. Repo layout and per-module commands live in `AGENTS.md` at the root and in each module; PR and CI process live in `skills/pr-workflow.md` and `skills/ci-troubleshooting.md`. Tests are required for every code change; do not report work as complete until the relevant tests pass. See Testing Is Required and `skills/testing-standards.md`.

## When to Use

- You need MAY's architecture, entry points, or CRD contract.
- You are tracing a Pod → Claim → Runner → Host flow.
- You are adding or changing a driver.
- You are debugging a stuck Claim, Runner, or Host.

## What MAY Does

MAY separates the request from the capacity: Claims connect a workload to a requested flavor, Runners provide the resources for that flavor, and Hosts supply the infrastructure that backs the Runners. Work arrives as Pods. MAY reacts to a Pod in a tenant namespace — one labelled `konflux-ci.dev/type=tenant` — when the Pod carries an annotation key beginning with `kueue.konflux-ci.dev/requests-`; the suffix after the prefix is the flavor.

The Claimer checks that label in code, and the Pod webhook scopes itself to tenant namespaces through `namespaceSelector`. A Claim requests a Runner for one workload. A Runner is the build environment reserved by at most one Claim.

StaticHost and DynamicHost are the hosts that back Runners, and drivers own them. One Kueue `ClusterQueue` is created per Runner that sets `spec.queue`. In the demo, Tekton PipelineRuns reach MAY as Pods through tekton-kueue's CEL mapping of the `build-platforms` param.

Placement is not uniform: Claims (and the workload Secret the Binder writes to) live in the Pod's tenant namespace. Autoscalers are preconfigured inputs a cluster operator installs in `WATCH_NAMESPACE` — the provisioner never creates them — and DynamicHosts are created there for matching pending Claims; their Runners live there too, next to the host. Static Runners are created in the StaticHost's namespace. The scheduler and the claim finalizer list reserved/free Runners in `WATCH_NAMESPACE`; pending Claims are listed cluster-wide (`NamespaceAll`).

## Modules and Entry Points

| Module | Entry point | Role | Status (2026-12-13) |
| --- | --- | --- | --- |
| `may/` | `may/cmd/main.go` | Core: Claimer, Gater, Scheduler, Binder, Provisioner. | Active. |
| `drivers/incluster/` | `drivers/incluster/cmd/main.go` | In-cluster host driver. | Reference implementation. Demo and development only. |
| `drivers/aws/` | `drivers/aws/cmd/main.go` | EC2-backed hosts. | Host reconcilers are scaffolds. The EC2 client exists but is not wired. |
| `drivers/ibm/` | `drivers/ibm/cmd/main.go` | IBM-backed hosts. | Scaffold only. |
| `may/pkg/driver/generic/` | n/a (library) | Shared `GenericHost` reconciler for `StaticHost`/`DynamicHost` that drivers wire a `Client` into. On first sight of a host it persists `status.state=Pending` itself; `ensureReady` provisions the instance and publishes `status.externalAddresses`, but nothing in this package writes `status.state=Ready` — the `ensureReady` code comments only note that "the healthchecker will move the Host to the Healthy state". A driver that wires a provider `Client` still needs a separate writer for `status.state=Ready`; observing that the instance is healthy without that writer leaves MAY waiting on `Pending` forever. | Library inside the `may` module, not its own module or `main`; no driver imports it yet (added in konflux-ci/may#245). |

Each module has its own `go.mod`, `Makefile`, `AGENTS.md`, and `Dockerfile`; there is no root `Makefile` and no `go.work` in the repository. Each module's `go.mod` is the source of truth for its Go version.

The core binary reads `WATCH_NAMESPACE`, a capacity-namespace scoping: it reaches the scheduler, claim controller, and DynamicHost provisioner for Runner/Autoscaler/DynamicHost lists and DynamicHost creation. Tenant-side resources are unaffected — pending Claims are scanned cluster-wide (`NamespaceAll`), and Claims themselves live in tenant namespaces. The garbage collector is constructed with the value but never reads it. When the variable is empty, startup logs "missing required environment variable" and continues; the lists lose their namespace filter (they become cluster-wide) and created DynamicHosts land without a namespace — the API server rejects a namespaced create with an empty namespace, so nothing is persisted and the provisioner logs the plain API rejection. The Pod webhook is registered unless `ENABLE_WEBHOOKS` equals the string `false`.

## Package Layout

The core controller module is split by resource:

- `may/internal/controller/provisioner/statichost/` — StaticHost reconciliation.
- `may/internal/controller/provisioner/dynamichost/` — DynamicHost, provisioner, garbage collector, and autoscaler reconciliation.
- `may/internal/controller/provisioner/runner/` — Runner lifecycle, hooks, and ClusterQueue management.
- `may/internal/controller/provisioner/runnerhook/` — Runner hook status.
- `may/internal/controller/provisioner/constants/` — constants shared by the provisioner packages.

`provisioner_controllers.go` wires the subpackage reconcilers. Shared constants that cross controller packages live in a small shared package; do not import one controller package from another.

## CRDs and the Scheduling Contract

| Kind | Purpose | Key spec fields | Status signals | Anchor |
| --- | --- | --- | --- | --- |
| `Claim` | Request for a Runner for one workload. | `spec.for` (name/kind/apiVersion/uid), `spec.flavor` | `status.conditions[type=Claimed]` with reasons `Scheduled`, `Pending`, `Unclaimable`. | `may/api/v1alpha1/claim_types.go` → `ClaimSpec`; `may/pkg/claim/claim.go` → `ConditionReasonScheduled`, `ConditionReasonPending`, `ConditionReasonUnclaimable` |
| `Runner` | Build environment reserved by at most one Claim. | `spec.flavor`, `spec.resources`, `spec.inUseBy`, `spec.queue.cohort`, `spec.hooks` | `status.conditions[type=Ready]` with reasons `Ready`, `Initializing`, `Cleaning`, `InitializationFailed`, `CleaningFailed`. Also `status.hooksStatus`. | `may/api/v1alpha1/runner_types.go` → `RunnerSpec`; `may/pkg/runner/runner.go` → `ConditionReasonReady`, `ConditionReasonInitializing`, `ConditionReasonCleaning`, `ConditionReasonInitializationFailed`, `ConditionReasonCleaningFailed` |
| `StaticHost` | Host serving a fixed number of Runners. | `HostCoreSpec` (`flavor`, `queue`, `status`, `rootKey`), `spec.runners.instances`, `spec.runners.resources`, `spec.runners.hooks` | `status.state`, `status.runners.ready`, `status.runners.notReady`, `status.pipelines`, `status.externalAddresses` | `may/api/v1alpha1/statichost_types.go` → `StaticHostSpec`; `may/api/v1alpha1/host_types.go` → `HostCommonStatus` |
| `DynamicHost` | Host backing exactly one Runner. | `HostCoreSpec`, `spec.runner.resources`, `spec.runner.hooks` | `status.state`, `status.runners`, `status.pipeline`, `status.externalAddresses` | `may/api/v1alpha1/dynamichost_types.go` → `DynamicHostSpec`; `may/api/v1alpha1/host_types.go` → `HostCommonStatus` |
| `DynamicHostAutoscaler` | Template that creates a DynamicHost per Pending Claim of one flavor. | `spec.flavor`, `spec.template.spec` | `status.conditions` | `may/api/v1alpha1/dynamichostautoscaler_types.go` → `DynamicHostAutoscalerSpec` |

All five CRDs are namespaced, while the Kueue `ClusterQueue` that `may` creates per Runner is cluster-scoped.

The Pod annotation key is `kueue.konflux-ci.dev/requests-<flavor>`. A Runner matches when `<flavor>` is a key of `spec.resources`. The flavors `localhost`, `local`, and `linux-x86-64` are hardcoded exclusions.

| Constant | Value | Set by / read by | Anchor |
| --- | --- | --- | --- |
| `RunnerTypeLabel` | `may.konflux-ci.dev/runner-type` | Values `static` and `dynamic`. Gates the Provisioner's Runner predicate. | `may/pkg/constants/constants.go` → `RunnerTypeLabel`; `may/internal/controller/provisioner/runner/runner_controller.go` → `SetupWithManager` |
| `RunnerIdLabel` | `may.konflux-ci.dev/runner-id` | StaticHost reconciler writes the instance index. | `may/pkg/constants/constants.go` → `RunnerIdLabel`; `may/internal/controller/provisioner/statichost/statichost_controller.go` → `ensureHostRunnersExists` |
| `RunnerNameLabel` | `may.konflux-ci.dev/runner` | Hook Pods. | `may/pkg/constants/constants.go` → `RunnerNameLabel`; `may/internal/controller/provisioner/runner/runner_controller.go` → `runNextHookPod` |
| `RunnerHookNameLabel` | `may.konflux-ci.dev/hook` | Hook Pods. | `may/pkg/constants/constants.go` → `RunnerHookNameLabel`; `may/internal/controller/provisioner/runner/runner_controller.go` → `runNextHookPod` |
| `RunnerHookPhaseLabel` | `may.konflux-ci.dev/hook-phase` | Values `provisioning` and `cleanup`. | `may/pkg/constants/constants.go` → `RunnerHookPhaseLabel`; `may/internal/controller/provisioner/constants/constants.go` → `RunnerHookPhaseLabelProvisioningValue`, `RunnerHookPhaseLabelCleanupValue` |
| `RunnerUIDLabel` | `may.konflux-ci.dev/runner-uid` | Hook Pods. Set to the Runner UID. | `may/pkg/constants/constants.go` → `RunnerUIDLabel`; `may/internal/controller/provisioner/runner/runner_controller.go` → `runNextHookPod` |
| `RunnerUserLabel` | `may.konflux-ci.dev/runner-user` | Hook Pods must carry it — the runner controller defaults it to the Runner UID, then overlays the Runner's own labels (`maps.Copy(ll, u.Labels)`), so a Runner labelled `may.konflux-ci.dev/runner-user=alice` produces hook Pods with `runner-user=alice`, not the UID. Host → Runner propagation is creation-only: `ensureRunnerExists` copies host labels only in the `IsNotFound` branch — the dynamic host's Runner gets the labels **once, at create**; later edits to the host's labels do not reach its existing Runner. (Static Runners recopy host labels on every `CreateOrPatch`.) A host labelled `runner-user` after its Runner exists therefore leaves the Runner unchanged — new hook Pods and the Binder keep the old value (or fall back to `/home/`). No controller sets this label on the Runner by default — see konflux-ci/may#260. | `may/pkg/constants/constants.go` → `RunnerUserLabel`; `may/internal/controller/provisioner/runner/runner_controller.go` → `runNextHookPod`; `may/internal/controller/provisioner/statichost/statichost_controller.go` → `ensureHostRunnersExists` (`CreateOrPatch` on every reconcile); `may/internal/controller/provisioner/dynamichost/dynamichost_controller.go` → `ensureRunnerExists` (create branch only); `may/internal/controller/binder/runnerbinder_controller.go` → `Reconcile` |
| `HostLabel` | `may.konflux-ci.dev/host` | Runner → owning host. | `may/pkg/constants/label.go` → `HostLabel`; `may/internal/controller/provisioner/statichost/statichost_controller.go` → `ensureHostRunnersExists`; `may/internal/controller/provisioner/dynamichost/dynamichost_controller.go` → `ensureRunnerExists` |
| `MayPodSchedulingGate` | `may.konflux-ci.dev/scheduling` | Webhook adds. Gater removes. | `may/pkg/constants/pod.go` → `MayPodSchedulingGate`; `may/internal/webhook/v1/pod_webhook.go` → `Default`; `may/internal/controller/gater/gater_controller.go` → `ensurePodCanBeScheduled` |
| `ClaimControllerFinalizer` | `may.konflux-ci.dev/reservation-controller` | Claim and reserved Runner. | `may/pkg/constants/constants.go` → `ClaimControllerFinalizer`; `may/internal/controller/scheduler/claim_controller.go` → `Reconcile`; `may/pkg/scheduler/scheduler.go` → `setInUseBy` |
| `HostControllerFinalizer` | `may.konflux-ci.dev/host-controller` | Core host finalizer. | `may/pkg/constants/label.go` → `HostControllerFinalizer`; `may/internal/controller/provisioner/statichost/statichost_controller.go` → `Reconcile`; `may/internal/controller/provisioner/dynamichost/dynamichost_controller.go` → `Reconcile` |
| `RunnerControllerFinalizer` | `may.konflux-ci.dev/runner-controller` | Provisioner Runner finalizer. | `may/internal/controller/provisioner/constants/constants.go` → `RunnerControllerFinalizer`; `may/internal/controller/provisioner/runner/runner_controller.go` → `Reconcile`, `finalize` |
| `InClusterDriverFinalizer` | `drivers.may.konflux-ci.dev/incluster` | Incluster driver's own finalizer. | `drivers/incluster/internal/controller/statichost_controller.go` → `InClusterDriverFinalizer` |
| Pipeline label | `tekton.dev/pipeline` | Claimer copies Pod → Claim; the Scheduler copies Claim → Runner: `SetInUseBy` copies the Claim's value when the Claim has the label (including an empty value) and removes the Runner's label when it does not. Host controllers mirror it into `status.pipelines` / `status.pipeline`. | `may/internal/controller/claimer/claimer_controller.go` → `pipelineLabelKey`; `may/pkg/constants/label.go` → `PipelineLabel`; `may/pkg/runner/runner.go` → `SetInUseBy`; `may/internal/controller/provisioner/statichost/statichost_controller.go` → `ensureRunnersInfoIsInStatus`; `may/internal/controller/provisioner/dynamichost/dynamichost_controller.go` → `ensureRunnersPipelinesAreInStatus` |
| `FieldOwnerOperator` | `may.konflux-ci.dev` | Declared in `may/pkg/constants/constants.go`. No caller today. | `may/pkg/constants/constants.go` → `FieldOwnerOperator` |

### Status semantics

`spec.status` is the requested `HostRequestedStatus`; the CRD enum is `Pending;Ready;Drain;Halted`. `status.state` is the observed `HostActualState`; its values are `Pending`, `Ready`, `Draining`, and `Drained`. The enum and the requested-status Go constants disagree: no requested-status constant matches `Drain` (the only drain-named requested-status constant is `HostStatusDrained = "Drained"`, which the enum rejects), so a `spec.status: Drain` host matches no driver case and is silently ignored. Drain diagnostics differ by driver: the incluster `DynamicHostReconciler` logs `requested status not implemented` with the requested value, while the `StaticHostReconciler` has no default log. The observed-state constants (`HostActualStateDraining`, `HostActualStateDrained`) are fine — only `HostRequestedStatus` is enum-mismatched. `Halted` is unimplemented on both sides. See konflux-ci/may#261.

On a Claim, the reason `Unclaimable` is declared and read by `IsUnclaimable`, but no controller sets it today. The `Runner` `Stopped` reason is gone and `HostStatusRunners.Stopped` is now `NotReady` (konflux-ci/may#259); the core fills it from the ready/not-ready Runner counts, not a condition reason.

### Immutable Fields

Fields that must not change after creation carry:

```go
// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="Value is immutable"
```

Examples include `HostCoreSpec.queue`, `Runner.spec.queue`, `Runner.spec.inUseBy`. For optional `omitempty` fields such as `Runner.spec.inUseBy`, a field-level `self == oldSelf` rule only forbids changing a present value; it does not by itself forbid `foo: {}` → `foo` absent unless you add a presence rule, e.g. `!has(oldSelf.foo) || has(self.foo)` at the parent scope. If presence counts as part of immutability, use that companion rule. For labels that must not change, use a `ValidatingAdmissionPolicy`; CRD field validation cannot make a label immutable.

## Reconciler Map

| Controller (Named) | Watches | Writes | Anchor |
| --- | --- | --- | --- |
| Pod webhook `mpod-v1.kb.io` | Pod CREATE in tenant namespaces. | Adds the scheduling gate. | `may/internal/webhook/v1/pod_webhook.go` → `PodCustomDefaulter` |
| `claimer` | Pods on create only, in tenant namespaces, with a flavor annotation present and not excluded. | Creates the Claim. | `may/internal/controller/claimer/claimer_controller.go` → `ensureClaimExists` |
| `gater` | Claim updates. | Removes the scheduling gate from the Pod. | `may/internal/controller/gater/gater_controller.go` → `ensurePodCanBeScheduled` |
| `claim` | Claims. Pods in `Succeeded`/`Failed`. Runner updates. | Runner `spec.inUseBy`, Claim conditions and finalizer. Deletes the Claim and linked Runners. | `may/internal/controller/scheduler/claim_controller.go` → `ClaimReconciler` |
| `runnerbinder` | Runners where `runner.IsReserved`. | The workload Secret named after the Claim. | `may/internal/controller/binder/runnerbinder_controller.go` → `RunnerBinderReconciler` |
| `runner` | Runners labelled `runner-type` `static` or `dynamic`. Owns Pods. Claim delete events requeue static Runners. | Runner `Ready` condition, hook Pods, and `ClusterQueue`. | `may/internal/controller/provisioner/runner/runner_controller.go` → `RunnerReconciler` |
| `runnerhooks` | Runners labelled `runner-type=static`. Owns Pods. | Runner `status.hooksStatus`. | `may/internal/controller/provisioner/runnerhook/runnerhook_controller.go` → `RunnerHookReconciler` |
| `statichost` | StaticHosts whose `status.state` is set and not `Pending`. Owns Runners. | Creates and deletes Runners. Updates host status. | `may/internal/controller/provisioner/statichost/statichost_controller.go` → `StaticHostReconciler` |
| `dynamichost` | DynamicHosts. Owns Runners. | Creates and deletes exactly one Runner. Updates host status. | `may/internal/controller/provisioner/dynamichost/dynamichost_controller.go` → `DynamicHostReconciler` |
| `dynamichost-provisioner` | Claims, DynamicHostAutoscalers, DynamicHosts. | Creates a DynamicHost for a Pending Claim. | `may/internal/controller/provisioner/dynamichost/dynamichost_provisioner.go` → `DynamicHostProvisioner` |
| `dynamichost-gc` | DynamicHosts whose `status.state` is `Drained`. | Deletes the DynamicHost. | `may/internal/controller/provisioner/dynamichost/dynamichost_gc.go` → `DynamicHostGarbageCollector` |
| `dynamichostautoscaler` | DynamicHostAutoscalers. | Nothing. No-op reconciler today. | `may/internal/controller/provisioner/dynamichost/dynamichostautoscaler_controller.go` → `DynamicHostAutoscalerReconciler` |

Controller registration is fixed in `may/cmd/main.go`; the provisioner's reconcilers come from a map, so their relative order is not guaranteed. Field indexers in `may/pkg/indexer` give the scheduler and finalizers direct lookups for free Runners, reserved Runners, and pending Claims.

## Controller Design

### Event-Driven Reconciliation

Controllers already watch the resources they own. Use `Owns` and field or index watches to receive child changes; do not add a manual `RequeueAfter` for an event another watch will deliver. Requeue only for time-based retries or external state that has no event source.

### Admission vs Reconciliation

Enforce resource invariants at admission, not by deleting or repairing invalid resources in a reconciler. Use CRD validation rules or a `ValidatingAdmissionPolicy` for immutability, enum constraints, and cross-field rules. A reconciler that deletes invalid resources leaves a window in which another controller can bind or act on them.

## End-to-End Flow

1. For static hosts, drivers prepare host infrastructure and set `status.state=Ready`; the core creates Runners, and the Provisioner runs provisioning hooks and marks them `Ready`, creating the `ClusterQueue` when requested.
2. A tenant Pod with a flavor annotation is gated by the webhook.
3. The Claimer creates a Claim; the scheduler reserves a `Ready` Runner whose resources include the flavor.
4. The Binder (triggered by the reserved Runner) writes the workload Secret with OTP credentials; independently, the Gater removes the scheduling gate once the Claim is `Claimed`. The Gater checks only the Claim condition, never the Secret, so a Pod can become schedulable before its credentials exist; admission or Pod-level readiness must not assume the Secret is present.
5. Claim deletion is triggered by two independent paths with different ownership semantics: the Pod watch matches by owner reference (the predicate requires `Failed`/`Succeeded`, and `HasOwnerReference` checks the Claim's ownership), but `deleteIfNeeded` looks the Pod up by `spec.for.name` in the Claim's own namespace and checks only the phase — it never compares UIDs, so a same-name replacement Pod with a terminal phase in that namespace can match the lookup and trigger deletion even though the watch would not associate it with the Claim. A Pod reaching `Failed`/`Succeeded` does not by itself delete the Claim; the Pod watch enqueues it, the terminal branch calls `deleteIfNeeded`, and the finalize path removes the reserved Runner. Only a still-`Pending` Claim ignores that path. Owner-ref GC acts only when the Pod object itself disappears from the API, a separate trigger. On a StaticHost a `Ready` host recreates its runners to match the requested instance count, so the runner is recycled, not permanently removed.
6. A pending Claim with a matching `DynamicHostAutoscaler` also gets a DynamicHost and one Runner created by the provisioner. This is additive, not exclusive: the scheduler still reserves a free Runner for a pending Claim when one exists, and the provisioner only refuses to create a second DynamicHost for the same Claim name (dedup keyed by the host's bare `c.Name`, not namespace+name; a `DynamicHost` in the capacity namespace with the same name counts as "exists" — cross-namespace same-name pending Claims therefore do not get one host each). The host is garbage-collected once drained, and cleanup begins only when the host's `status.state` reaches `Drained` — the provisioner does not bind the host or its Runner to the Claim, so the claim's deletion alone does not start that path; the reserved-of-record Runner is deleted by the claim controller, after which the host goes `Draining`/`Drained`.

Executable examples live in `may/test/e2e/full_flow_test.go`, `may/test/e2e/dynamichost_test.go`, and `may/test/e2e/dynamichostautoscaler_test.go`.

## Driver Contract and Adding a Driver

A driver owns `StaticHost` and `DynamicHost` reconciliation and writes `status.state`; the core creates and deletes Runners. The core waits while `status.state` is nil or `Pending`. A driver sets `status.state=Ready` once its host resources exist; the incluster driver treats resource creation as acceptance and does not probe runner availability, while a production driver should probe acceptance before setting Ready.

A driver adds its own finalizer and removes it after its resources are gone, while the core's `may.konflux-ci.dev/host-controller` finalizer is separate and independently managed. Requested state is `spec.status`; observed state is `status.state`. On StaticHosts the core reacts to observed `Draining` and `Drained` (deletes unused Runners, moves to `Drained` when none remain). On DynamicHosts the core is the writer: it sets `Draining` when the Runner is marked for deletion, `Drained` when the Runner is gone, and the garbage collector deletes `Drained` hosts.

`drivers/incluster` is the reference implementation for demo and development only. It creates one Secret, Pod, and Service per host and reaches runners over SSH.

### Driver Identity and Watches

A driver watches only the hosts it owns. Give each driver a stable label and finalizer. A new driver must record ownership on every resource it creates (owner reference to the Host, UID-keyed), verify it before accepting an existing same-named object as ready, and treat unverified collisions as conflicts rather than silently adopting them — the reference driver does the opposite: it accepts or deletes same-named Pods/Secrets/Services keyed only on `h.Name` (no owner-reference or label check anywhere), marks the Host Ready after the existence checks pass, and deletes them in finalize. Copying it verbatim lets a driver mark a Host Ready based on an unrelated object, and finally delete it.

- Label: `may.konflux-ci.dev/driver: <name>`
- Finalizer: `drivers.may.konflux-ci.dev/<name>`

Use the label in the manager cache and watch selector so multiple drivers can coexist. Keep the driver label fixed for the lifetime of a host — if it changes after the driver adds its finalizer, the label-filtered cache no longer returns the host to finish cleanup. Initialize `status.state=Pending` when the driver first accepts a host.

To add a new driver, copy `drivers/incluster` as the starting point, then:
1. Create a new module under `drivers/<name>/` with its own `go.mod`, `Makefile`, `Dockerfile`, and `AGENTS.md`.
2. Add an entry point `cmd/main.go` under the module root. Register the manager and reconcilers.
3. Add `StaticHostReconciler` and `DynamicHostReconciler` in the module's `internal/controller/`.
4. Implement the status contract: initialize `status.state=Pending`. Set `Ready` once host resources exist. A production driver should probe acceptance first.
5. Add your own finalizer `drivers.may.konflux-ci.dev/<name>`. Remove it after provider resources are gone.
6. Add RBAC through `+kubebuilder:rbac` markers. Run `make -C drivers/<name> manifests`.
7. Add an envtest suite under `internal/controller/` and a Kind e2e suite under `test/e2e/`.
8. Document the module in its `AGENTS.md`. Add it to the module table in this guide.

## Cloud Driver Design

- Make cloud resources discoverable and deletable by tag. For AWS, tag EC2 instances `MultiPlatformManaged=true` at creation and scope IAM terminate permissions to that tag; a driver must not have delete rights over arbitrary instances. (The AWS EC2 client already tags instances this way.)
- Treat cloud APIs as retryable. Pass a stable idempotency token (`ClientToken` for EC2 `RunInstances`) and reject an empty token before calling the API. **Target contract, not yet met by the AWS client** (`buildRunInstancesInput` sets no `ClientToken`).
- Return typed errors for conditions reconcilers must branch on: instance not found, instance not running, and SSH probe failed. Branch with `errors.Is` or `errors.As`, never by matching error strings. **Target contract, not yet met by the AWS client** ("not found"/"not running" are formatted strings). A probe exists for AWS: `SSHReady` checks instance running + address found, then `SSHPortOpen` dials TCP/22 (`drivers/aws/internal/ec2/ssh_probe.go`). It lives in `internal/` and depends on EC2 instance lookup, so it is not importable from a sibling driver — a driver under `drivers/<name>/` needs its own address-to-TCP probe (the idea is reusable; the code is not). Keep the probe minimal (a TCP dial is enough to make readiness observable); the gap on AWS is error classification, not the probe's existence.
- CI workflows that create cloud resources must terminate leftovers in an `always()` cleanup step.

## Testing Is Required

Tests are part of every code change, not a follow-up. Run them yourself; do not ask the user to run them for you. Do not report a change as complete until the relevant tests pass.

- Run `make -C may test` for core changes and `make -C drivers/<name> test` for driver changes. Add the module's e2e target when the change affects cluster behavior and the environment is available.
- When a change crosses modules, run tests in every affected module.
- Update existing specs when behavior changes. Add specs for every new behavior, branch, and error path.
- Coverage is part of the change: new code needs tests, and changed code needs its tests updated. The module's `make test` writes `cover.out` (basic-block coverage via `covermode=atomic`); inspect it, but remember a compound condition can look covered without exercising every outcome — walk new branches in the diff and confirm each has a test that fails without the code. `make -C may report-coverage` builds the HTML report for the core module.
- Follow `skills/testing-standards.md` for Ginkgo/Gomega structure, style, and organization.

If a test cannot run, say so explicitly and state what remains unverified. Do not claim completion from a code read or a compile-only check. If `controller-gen` fails because a parent `go.work` excludes the module, prefix the test command with `GOWORK=off`.

## CI

- Pin GitHub Actions to full commit SHAs with a trailing human-readable version comment such as `# v7`. Update action pins in a dedicated change.
- Keep expensive cloud e2e jobs scoped to relevant changes; do not create AWS instances on every push.
- In e2e suites, install CRDs before starting a controller manager so its caches can list MAY types.
- CI runs the module's `make test`, `make lint`, and e2e targets; local checks should use the same targets.
- Generated CRDs, RBAC, and deepcopy files are never hand-edited; regenerate with `make manifests generate`.

## Metrics

- Namespace: `may`.
- Subsystem: singular resource name (`runner`, `claim`, `pod`). Known exception: the Pod webhook's `may_pods_gated` uses the plural `pods`; kept as-is to avoid breaking consumers.
- Name: past-tense verb or state (`created`, `matched`, `cleaning_failed`); full name `may_runner_cleaning_failed`.
- Qualify with the owning resource when two controllers could emit the same concept: `may_host_runners_deleted` vs `may_runner_deleted`.
- The Go variable name matches the metric name in camelCase: `may_host_runners_created` → `runnersCreated`; `may_runner_initialized` → `runnerInitialized`.
- Increment only inside the guard that confirms the state changed, so re-reconciles do not double-count.
- Test metrics with `testutil.ToFloat64` deltas, including a negative case where the metric must not increment.

## Load-Bearing Decisions

| Decision                                                           | Enforced at                                                                                                                           |
| ------------------------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------- |
| Claim, Runner, and Host are separate kinds.                        | `may/api/v1alpha1/claim_types.go`, `may/api/v1alpha1/runner_types.go`, `may/api/v1alpha1/host_types.go`                               |
| Core owns Runners. Drivers own Hosts.                              | `may/internal/controller/provisioner/statichost/statichost_controller.go` → `Reconcile` waits on `status.state`                                  |
| Flavor matches a Runner resource key, not a field.                 | `may/pkg/scheduler/scheduler.go` → `findBestRunner`                                                                                   |
| Gate is added by the webhook and removed by a separate controller. | `may/internal/webhook/v1/pod_webhook.go` → `Default`; `may/internal/controller/gater/gater_controller.go` → `ensurePodCanBeScheduled` |
| One ClusterQueue per Runner. Borrowing is disabled. `ClusterQueue` is cluster-scoped and keyed by Runner name, so Runner names must be unique cluster-wide — distinct cohorts do not help; `ensureClusterQueue` updates and `finalize` deletes by name, so name collisions corrupt or delete the wrong queue regardless of cohort. | `may/internal/controller/provisioner/runner/runner_controller.go` → `ensureClusterQueue` sets `BorrowingLimit` to zero; `finalize` deletes by `u.Name` only |
| Hooks run as Pods. `CleaningFailed` Runners are retained.          | `may/internal/controller/provisioner/runner/runner_controller.go` → `runNextHookPod`, `finalize` returns early on `CleaningFailed`    |
| Credentials are handed over as an OTP, not a mounted key.          | `may/internal/controller/binder/runnerbinder_controller.go` → `Reconcile` POSTs to `/store-key`                                       |
| Each component is its own Go module.                               | `may/go.mod`, `drivers/aws/go.mod`, `drivers/ibm/go.mod`, `drivers/incluster/go.mod`                                                  |

## Troubleshooting

For CI-only failures, use `skills/ci-troubleshooting.md` instead of the following table:

| Symptom | Likely cause | Where to look |
| --- | --- | --- |
| Pod stays `SchedulingGated`. | The Claim is not yet `Claimed`, or the Gater is not running. | `may/internal/controller/gater/gater_controller.go` → `ensurePodCanBeScheduled`; `may/pkg/claim/claim.go` → `IsClaimed` |
| No Claim exists for a gated Pod. | The Claimer is not running or failed to create the Claim. A gate added earlier can remain after the tenant label or flavor annotation is removed. | `may/internal/controller/claimer/claimer_controller.go` → `Reconcile`, `SetupWithManager`; `may/internal/webhook/v1/pod_webhook.go` → `Default` |
| Claim `Pending`, message `no available runner`. | No Runner is both Ready and unreserved in `WATCH_NAMESPACE`. | `may/pkg/scheduler/scheduler.go` → `listFreeRunners` |
| Claim `Pending`, message `no available runner for flavor <f>`. | Ready Runners exist, but none has `<f>` as a key of `spec.resources`. | `may/pkg/scheduler/scheduler.go` → `findBestRunner`; compare `Claim.spec.flavor` with `Runner.spec.resources` |
| Runner stuck `Initializing`. | `ensureRunnerIsProvisioned` reads `status.hooksStatus.provisioning`, not the Pod directly. Status is written from the owned hook Pod (`runnerhook_controller.go` → `Owns(&corev1.Pod{})`), which works for both static and dynamic Runners once the Pod exists — but the direct Runner watch on the hook reconciler is filtered to `runner-type=static`, so a Dynamic Runner's *Runner-object* events do not enqueue the hook reconciler until the owned Pod's own update fires it. On a Dynamic Runner stuck before any hook Pod is observed, check for hook Pods labelled `may.konflux-ci.dev/hook` (hook name) and `may.konflux-ci.dev/hook-phase` (provisioning/cleanup); after the Pod runs, status flows from Pod events. On a Static Runner, the `static`-only Runner predicate does not hide anything the owned-Pod watch doesn't cover. | `may/internal/controller/provisioner/runner/runner_controller.go` → `ensureRunnerIsProvisioned`; `may/internal/controller/provisioner/runnerhook/runnerhook_controller.go` → `SetupWithManager` (predicate + `Owns`); Pod `p-<runner>-<hook>` |
| Runner `InitializationFailed`. | A provisioning hook Pod failed. The message carries the Pod name. | `may/internal/controller/provisioner/runner/runner_controller.go` → `ensureRunnerIsProvisioned`; Pods labelled `may.konflux-ci.dev/hook-phase=provisioning` |
| Runner `CleaningFailed` and never deleted. | A cleanup hook failed. `finalize` returns early and keeps the finalizer, by design. | `may/internal/controller/provisioner/runner/runner_controller.go` → `finalize` |
| Runner ignored by the Provisioner. | `may.konflux-ci.dev/runner-type` is missing or outside `{static, dynamic}`. | `may/internal/controller/provisioner/runner/runner_controller.go` → `SetupWithManager` predicate |
| Host `status.state` nil or `Pending`, and no Runners appear. | The driver has not marked the host Ready. | Driver `StaticHostReconciler` / `DynamicHostReconciler` |
| Host stays `Ready` after `spec.status: Drain`. | `spec.status: Drain` matches no Go constant, so the driver's switch falls through silently. See konflux-ci/may#261. | `drivers/incluster/internal/controller/statichost_controller.go` → `Reconcile` |
| No ClusterQueue for a Ready Runner. | The Runner has no `spec.queue`. | `may/internal/controller/provisioner/runner/runner_controller.go` → `ensureClusterQueueExists` |
| Workload Secret never created. | The OTP server is unreachable, or `otp-tls-secrets` / the Runner Secret is missing. | `may/internal/controller/binder/runnerbinder_controller.go` → `Reconcile` |
| Pod schedules with no gate. | The Pod was admitted without the webhook (`ENABLE_WEBHOOKS=false`) — but the Claimer runs independently of the webhook, so in a tenant namespace with a supported flavor that admitted Pod can still get a Claim. | `may/cmd/main.go` → `main` (`ENABLE_WEBHOOKS` guard); `may/internal/controller/claimer/claimer_controller.go`; `may/config/webhook/manifests_patch.yaml` |
| No Claim for an admitted Pod. | Claimer is not running or the namespace is not a tenant (no `konflux-ci.dev/type=tenant` label), or the flavor is excluded (`localhost`, `local`, `linux-x86-64`) — independent of the webhook. | `may/pkg/pod/excluded.go`; `may/pkg/constants/constants.go` → `TenantNamespaceLabelKey`/`TenantNamespaceLabelValue`; `may/internal/controller/claimer/claimer_controller.go` → `Reconcile` |
| Runner/Autoscaler/DynamicHost behavior odd, or DynamicHost created without a namespace. | `WATCH_NAMESPACE` is unset; those lists lose their namespace filter and created DynamicHosts land without a namespace. | `may/cmd/main.go` → `main`; `may/pkg/scheduler/scheduler.go` → `listFreeRunners`; `may/internal/controller/provisioner/dynamichost/dynamichost_provisioner.go` → `retrieveData` |
| `git status` is dirty after `make test`. | The target regenerated CRD, RBAC, or deepcopy files because the committed output did not match the generated result. | `may/Makefile` → `test`; review and commit the regenerated files |
| `controller-gen` fails with `directory prefix . does not contain modules listed in go.work`. | A parent workspace `go.work` does not include this module. | Prefix the command with `GOWORK=off` |

## Keeping the Docs Current

This guide, `skills/pr-workflow.md`, `skills/ci-troubleshooting.md`, `AGENTS.md`, and the per-module `AGENTS.md` files describe a repository under active construction. Anything in them can go stale silently. The rule for code changes that make a skill statement wrong:

**Update the affected skill in the same PR as the code fix.** Do not open a separate docs PR first and leave the guide wrong on `main` in the meantime. "The doc is stale" is not an acceptable outcome of a merged code change.

What to change: only what the code change actually made stale — wrong path, wrong constant name, wrong claim about existing behavior, wrong listed status/field, wrong default, wrong test command. Do not add new sections, features, or history unless the PR introduces a genuinely new entry point (module/binary), CRD kind, reconciler, driver, or skill that did not exist before; then the minimal table/section entry is in scope. Anything else — extra guidance, rewording, "while I'm here" expansion — bloats the guide and makes it stop being trustworthy.

**Factual drift is the sole trigger.** If the code change makes an existing skill statement wrong — a moved path the guide documents counts even if behavior is identical — the same PR fixes the statement. If nothing an existing skill statement says has been made wrong, no edit is required, even for renames, formatted code, or pure refactors; "behavior-neutral" is not the test. If a change merely reveals that this guide drifted without making it newly wrong, updating is optional cleanup — but the same-PR rule still binds whenever the PR makes an existing statement wrong.

Sweep, don't expand: grep the skill files for the old term before committing. If nothing in the code/behavior you touched moved, nothing to edit.

## Code Standards

- For Go coding standards used in this repo, see `skills/go-coding-standards.md`.
- For testing and test-coding standards used in this repo, see `skills/testing-standards.md`.
