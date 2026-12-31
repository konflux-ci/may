/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package scheduler

import (
	"context"
	"fmt"
	"slices"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	maykonfluxcidevv1alpha1 "github.com/konflux-ci/may/api/v1alpha1"
)

// chaosFixture bundles a shared live fake client, a ChaosClient decorator, and
// a Scheduler backed by that ChaosClient.
type chaosFixture struct {
	live  client.WithWatch
	chaos *ChaosClient
	sched Scheduler
}

// newChaosReplicas creates replicas independent chaosFixture instances backed
// by a single shared live fake client, each with its own ChaosClient and seed.
func newChaosReplicas(
	ctx context.Context,
	namespace string,
	replicas int,
	seed int64,
	objs ...client.Object,
) []*chaosFixture {
	live := newFakeClient(ctx, objs...)
	twin := chaosTwinFactory(func(mirrored ...client.Object) client.WithWatch {
		return newFakeClient(ctx, mirrored...)
	})
	out := make([]*chaosFixture, 0, replicas)
	for i := range replicas {
		cc := newChaosClient(chaosConfig{
			Live:    live,
			NewTwin: twin,
			Seed:    seed + int64(i),
			Mirror: []client.ObjectList{
				&maykonfluxcidevv1alpha1.RunnerList{},
				&maykonfluxcidevv1alpha1.ClaimList{},
			},
		})
		out = append(out, &chaosFixture{live: live, chaos: cc, sched: New(cc, live.Scheme(), namespace)})
	}
	return out
}

// newChaosFixture creates a single-replica chaosFixture seeded with objs.
//
//nolint:unparam
func newChaosFixture(
	ctx context.Context,
	namespace string,
	seed int64,
	objs ...client.Object,
) *chaosFixture {
	return newChaosReplicas(ctx, namespace, 1, seed, objs...)[0]
}

const (
	// rawReadyConditionType is the literal Ready condition type checked by the independent oracle.
	rawReadyConditionType = "Ready"
	// rawClaimedConditionType is the literal Claimed condition type checked by the independent oracle.
	rawClaimedConditionType = "Claimed"
	// rawPendingReason is the literal Pending condition reason checked by the independent oracle.
	rawPendingReason = "Pending"
)

// rawRunnerReady reports whether r carries a Ready condition with status True,
// inspecting Status.Conditions directly without going through pkg/runner helpers.
func rawRunnerReady(r maykonfluxcidevv1alpha1.Runner) bool {
	for _, cond := range r.Status.Conditions {
		if cond.Type == rawReadyConditionType {
			return cond.Status == metav1.ConditionTrue
		}
	}
	return false
}

// rawClaimPending reports whether c carries a Claimed=False condition with
// reason Pending.
func rawClaimPending(c maykonfluxcidevv1alpha1.Claim) bool {
	for _, cond := range c.Status.Conditions {
		if cond.Type != rawClaimedConditionType {
			continue
		}
		return cond.Status == metav1.ConditionFalse && cond.Reason == rawPendingReason
	}
	return false
}

// claimKey returns the "namespace/name" identifier for c.
func claimKey(c maykonfluxcidevv1alpha1.Claim) string {
	return c.Namespace + "/" + c.Name
}

// reservationsByClaim lists all Runners in cli and maps each reserving Claim's
// "namespace/name" key to the sorted slice of Runner names reserved for it.
func reservationsByClaim(ctx context.Context, cli client.Client) (map[string][]string, error) {
	rl := maykonfluxcidevv1alpha1.RunnerList{}
	if err := cli.List(ctx, &rl); err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, item := range rl.Items {
		if item.Spec.InUseBy == nil {
			continue
		}
		key := item.Spec.InUseBy.Namespace + "/" + item.Spec.InUseBy.Name
		out[key] = append(out[key], item.Name)
	}
	for k := range out {
		slices.Sort(out[k])
	}
	return out, nil
}

// checkReservationIntegrity inspects every reserved Runner in cli and returns
// human-readable defect messages for any missing claimFinalizer or mismatched
// pipeline label (when pipelineOf maps the Claim key to an expected pipeline).
func checkReservationIntegrity(ctx context.Context, cli client.Client, pipelineOf map[string]string) ([]string, error) {
	rl := maykonfluxcidevv1alpha1.RunnerList{}
	if err := cli.List(ctx, &rl); err != nil {
		return nil, err
	}
	var defects []string
	for _, item := range rl.Items {
		if item.Spec.InUseBy == nil {
			continue
		}
		key := item.Spec.InUseBy.Namespace + "/" + item.Spec.InUseBy.Name
		if !slices.Contains(item.Finalizers, claimFinalizer) {
			defects = append(defects, fmt.Sprintf("runner %s is reserved for %s without the claim finalizer", item.Name, key))
		}
		if want, ok := pipelineOf[key]; ok && item.Labels[tektonPipelineLabel] != want {
			defects = append(defects, fmt.Sprintf(
				"runner %s reserved for %s carries pipeline label %q, want %q",
				item.Name, key, item.Labels[tektonPipelineLabel], want,
			))
		}
	}
	return defects, nil
}

// isAllowedRaceOutcome reports whether err is a benign concurrent scheduling
// outcome: nil, Conflict, NoAvailableRunner, NoAvailableRunnerForFlavor,
// ClaimNotSchedulable, or any error accepted by extra.
func isAllowedRaceOutcome(err error, extra ...func(error) bool) bool {
	if err == nil || apierrors.IsConflict(err) {
		return true
	}
	if IsNoAvailableRunner(err) || IsNoAvailableRunnerForFlavor(err) || IsClaimNotSchedulable(err) {
		return true
	}
	for _, allow := range extra {
		if allow(err) {
			return true
		}
	}
	return false
}
