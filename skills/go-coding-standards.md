---
name: go-coding-standards
description: >
  Use when writing or reviewing Go code in MAY to apply the project's standards
  for simplicity, readability, performance, and maintainability.
---

# Go Coding Standards

## Overview

Team preferences for writing Go in MAY. Apply them to every code change.

## When to Use

- You are writing new Go code in MAY.
- You are reviewing a Go change.
- You are refactoring a controller, helper, or test.

## Code Style

### 1. Fewer Lines, Better Readability

Eliminate unnecessary variables and boilerplate.
Avoid comments that restate an obvious name or implementation. Add a short
comment when the reason for a branch, guard, or workaround is not obvious from
the code.

```go
// Prefer
return ctrl.Result{RequeueAfter: time.Minute}, nil

// Avoid
result := ctrl.Result{RequeueAfter: time.Minute}
return result, nil
```

### 2. DRY — Extract Repeated Logic into Helpers

```go
func labelSelector(key, value string) client.MatchingLabels {
    return client.MatchingLabels{key: value}
}
```

### 3. Modularize — Small, Reusable Pieces

Keep one controller or cohesive concern per file. Separate reconciliation flow
from reusable helpers.

```go
// statichost_controller.go — StaticHost reconciliation
// dynamichost_controller.go — DynamicHost reconciliation
// Each file owns one controller; shared helpers stay with the package.
```

When a file grows large, split it into `X.go` and `X_helpers.go`. `X.go` keeps
workflow-specific functions; `X_helpers.go` keeps reusable utilities used by
multiple callers. Apply the same split to tests: `X_test.go` and
`X_helpers_test.go`.

Keep controller tests next to the controller in `*_test.go`; shared envtest
setup belongs in the package's `suite_test.go`.

### 4. Single Responsibility — One Function, One Task

```go
func (r *StaticHostReconciler) ensureHostIsReady(ctx context.Context, h maykonfluxcidevv1alpha1.StaticHost) error {
    return errors.Join(
        r.ensureHostRunnersExists(ctx, &h),
        r.ensureExtraHostRunnersAreDeleted(ctx, &h),
    )
}
```

The helper performs one step; the reconciler decides when to call it.

### 5. Return Early — Guard Clauses Over Nesting

Fail fast at the top; keep the happy path at the lowest indentation level.

```go
func (r *RunnerReconciler) finalize(ctx context.Context, u maykonfluxcidevv1alpha1.Runner) error {
    if runner.IsNotReadyWithReason(u, runner.ConditionReasonCleaningFailed) {
        return nil
    }
    if runner.SetNotReadyCleaning(&u) {
        return r.Status().Update(ctx, &u)
    }
    // ... happy path continues at base indentation
}
```

## Reconciler Conventions

- After an API write (`Update`, `Status().Update`), return early. The write triggers another reconcile; continuing in the same cycle risks acting on a stale object.
- Check pointers before dereferencing them. `Spec.InUseBy`, `Spec.Hooks`, and condition slices are commonly nil.
- Treat `NotFound` on `Get` of the reconcile target as a no-op with `client.IgnoreNotFound` or `apierrors.IsNotFound`; the object may have been deleted. For required dependencies the reconcile cannot succeed without — Secrets, ConfigMaps, a runner's Secret — surface the error (or requeue with a bounded backoff); the target write will never happen otherwise, and the caller needs to know.

## Error Handling

- Return or wrap an error unless absence is the expected state. Use `client.IgnoreNotFound` or `apierrors.IsNotFound` for missing objects; do not swallow other errors.
- Wrap with context using `%w`: `fmt.Errorf("terminate instance %s: %w", id, err)`. Callers must be able to use `errors.Is` and `errors.As`.
- Use sentinel or typed errors for conditions callers must branch on. Branch with `errors.Is` or `errors.As`, never by matching error strings.
- Aggregate independent errors with `errors.Join` so every failure is visible.
- Keep helpers unexported unless another package needs them. A small exported surface is easier to keep compatible.

## Naming and API Surface

- Name helpers and options by the state they produce (`withDeletionTimestamp`, `withCleaningCondition`), not by generic actions (`setup`, `configure`).
- Use constants for repeated strings that carry API meaning: label keys, finalizers, ports, protocol names, and cloud tags.
- Avoid named return values unless they materially improve readability. The codebase generally uses explicit returns.
- Prefer `slices.Contains`, `slices.Delete`, `maps.Copy`, and similar stdlib helpers over manual loops.
- Prefer variadic options over boolean parameters when a helper has optional behavior; boolean arguments hide intent at the call site.

## Repository Hygiene

- Remove commented-out code. Keep old code in a branch or in git history.
- Use `TODO(@konflux-ci): ...` for known gaps and follow-up work; keep ticket references out of ordinary comments.
- New files use the current copyright year.
- Do not make cosmetic changes to kubebuilder-scaffolded files; keep edits behavioral and minimal.
- Keep a change scoped. Move unrelated cleanups to a separate change.

## Performance and Memory

Reconcile loops run frequently under load — these patterns matter.

| Guideline | Detail |
|-----------|--------|
| **Avoid allocations in hot paths** | Don't create slices/maps inside tight loops; reuse or lift outside. |
| **Pre-allocate when size is known** | `make([]corev1.Pod, 0, len(items))` instead of `var pods []corev1.Pod`. |
| **Pointer receivers for large structs** | `RunnerReconciler` methods use pointer receivers to avoid copying. |
| **Respect `ctx.Done()`** | Check context cancellation in long-running cloud provider calls. |
| **Prevent goroutine leaks** | Always pair goroutines with context or done-channel cleanup. |
| **Bounded retries, correctly scoped** | Bound *operation-level* retries (API calls, dialing) with a hard attempt limit **and** exponential backoff, and each blocking attempt with a per-attempt deadline (`context.WithTimeout`, or a client that honors one) — a loop with only backoff, or attempts with no deadline, shares the reconcile/manager context's lifetime and can pin a worker indefinitely. For *reconciliation-level* retries of "wait for dependency" states, requeue idempotently (`RequeueAfter`) rather than failing permanently; no attempt cap on requeues — recovery happens by reported condition or next event, not by exhaustion. |

## Quick Reference

| Principle | Do | Don't |
|-----------|----|-------|
| Brevity | `return ctrl.Result{}, err` | Assign to temp var, then return |
| DRY | Helper for repeated label selectors | Copy-paste the same 3 lines |
| Modularity | One controller per file | 500-line god function |
| Single responsibility | Reconciler dispatches, helper executes | Reconciler does everything inline |
| Guard clauses | `if err != nil { return }` at top | Deeply nested if/else chains |
| Error handling | `fmt.Errorf("...: %w", err)` | `return err` with no context |
| Error aggregation | `errors.Join(a, b)` | Drop one of several independent errors |
| Constants | `constants.HostLabel` | `"may.konflux-ci.dev/host"` |
| Nil safety | Check `Spec.InUseBy` before dereferencing | Dereference before checking |
| Stdlib | `slices.Contains(xs, x)` | Hand-written membership loop |
| Allocations | `make([]corev1.Pod, 0, count)` | `var pods []corev1.Pod` inside a loop |
| Context | `select { case <-ctx.Done(): }` | Blocking call with no cancellation |
| Retries | `RequeueAfter: backoff` | `for { retry() }` |

For Go-specific pitfalls to avoid (nil interfaces, nil map writes, unsafe type assertions, etc.),
see the Go-Specific Pitfalls table in `skills/testing-standards.md`.

## Review Checklist

Before submitting code, verify:

- [ ] No comments that restate obvious names; non-obvious branches have a why-comment
- [ ] No duplicated logic that should be a helper
- [ ] Functions each have a single, clear responsibility
- [ ] Guard clauses used instead of deep nesting
- [ ] API writes return early instead of continuing the same reconcile
- [ ] `NotFound` on the reconciler's target object handled as a no-op; `NotFound` on a required dependency surfaces the error (or a bounded requeue), never silently swallowed
- [ ] Errors returned or wrapped; no silent suppression
- [ ] `%w` used; sentinel/typed errors checked with `errors.Is`/`errors.As`
- [ ] Independent errors aggregated with `errors.Join`
- [ ] Repeated API strings use constants
- [ ] Named returns avoided unless justified
- [ ] Manual loops replaced with `slices`/`maps` helpers
- [ ] Slices/maps pre-allocated when capacity is known
- [ ] Context cancellation respected in cloud/network calls
- [ ] Retries: operation-level bounded (backoff/context); reconcile-level requeues are idempotent (no hard attempt cap — recovery via event or condition)
- [ ] No commented-out code
- [ ] Existing tests updated and new behavior covered by new tests
- [ ] No references to specific Jira tasks in comments that are not `TODO`
- [ ] `make -C may test` and `make -C drivers/<name> test` pass
