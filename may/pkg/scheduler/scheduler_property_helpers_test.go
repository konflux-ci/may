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
	"fmt"
	"math/rand/v2"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	maykonfluxcidevv1alpha1 "github.com/konflux-ci/may/api/v1alpha1"
	"github.com/konflux-ci/may/pkg/runner"
)

// propChooser abstracts bounded integer selection over either a seeded PRNG or
// a fuzzer byte stream.
type propChooser interface {
	choose(n int) int
}

// seedChooser implements propChooser using a deterministic *rand.Rand source.
type seedChooser struct {
	source *rand.Rand
}

// choose returns a pseudo-random integer in [0, n), or 0 when n <= 0.
func (ch seedChooser) choose(n int) int {
	if n <= 0 {
		return 0
	}
	return ch.source.IntN(n)
}

// byteChooser implements propChooser by cycling through a fuzzer-supplied byte slice.
type byteChooser struct {
	data []byte
	pos  int
}

// choose consumes the next byte from ch.data (wrapping at the end) modulo n,
// returning 0 when n <= 0 or ch.data is empty.
func (ch *byteChooser) choose(n int) int {
	if n <= 0 || len(ch.data) == 0 {
		return 0
	}
	b := ch.data[ch.pos%len(ch.data)]
	ch.pos++
	return int(b) % n
}

// pickName selects an element from names using ch, or returns "" if names is empty.
func pickName(ch propChooser, names []string) string {
	if len(names) == 0 {
		return ""
	}
	return names[ch.choose(len(names))]
}

// freeReadyRunners filters rr to Runners in namespace that are unreserved, not
// being deleted, and have Ready=True.
func freeReadyRunners(rr []maykonfluxcidevv1alpha1.Runner, namespace string) []maykonfluxcidevv1alpha1.Runner {
	out := make([]maykonfluxcidevv1alpha1.Runner, 0, len(rr))
	for _, r := range rr {
		if r.Namespace != namespace || r.Spec.InUseBy != nil {
			continue
		}
		if r.DeletionTimestamp != nil || !rawRunnerReady(r) {
			continue
		}
		out = append(out, r)
	}
	return out
}

// eligibleRunnerNames returns the names of free, Ready Runners in namespace
// whose Spec.Resources contain c.Spec.Flavor.
func eligibleRunnerNames(
	rr []maykonfluxcidevv1alpha1.Runner,
	c maykonfluxcidevv1alpha1.Claim,
	namespace string,
) []string {
	names := []string{}
	for _, r := range freeReadyRunners(rr, namespace) {
		if _, ok := r.Spec.Resources[corev1.ResourceName(c.Spec.Flavor)]; ok {
			names = append(names, r.Name)
		}
	}
	return names
}

// propNamespaceOther is a foreign namespace used to verify namespace isolation in generated clusters.
const propNamespaceOther = "other-namespace"

// propResourceKeys is the pool of Runner resource flavor keys drawn during cluster generation.
var propResourceKeys = []string{"a", "b", "c"}

// propFlavors is the pool of Claim flavors drawn during cluster generation, including "d" which no Runner advertises.
var propFlavors = []string{"a", "b", "c", "d"}

// drawResourceKeys selects a random subset of propResourceKeys using ch.
func drawResourceKeys(ch propChooser) []string {
	keys := make([]string, 0, len(propResourceKeys))
	for _, key := range propResourceKeys {
		if ch.choose(2) == 0 {
			keys = append(keys, key)
		}
	}
	return keys
}

// readinessOption returns a Runner option setting Ready=True, Initializing,
// Cleaning, or no Ready condition at all.
func readinessOption(ch propChooser) func(*maykonfluxcidevv1alpha1.Runner) {
	switch ch.choose(4) {
	case 0:
		return withRunnerReadyCondition(metav1.ConditionTrue, runner.ConditionReasonReady)
	case 1:
		return withRunnerReadyCondition(metav1.ConditionFalse, runner.ConditionReasonInitializing)
	case 2:
		return withRunnerReadyCondition(metav1.ConditionFalse, runner.ConditionReasonCleaning)
	default:
		return withoutRunnerReadyCondition()
	}
}

// reservationOption returns a Runner option reserving the Runner for either c
// (when in a foreign namespace) or an unrelated Claim.
func reservationOption(
	ch propChooser, namespace string, c maykonfluxcidevv1alpha1.Claim,
) func(*maykonfluxcidevv1alpha1.Runner) {
	if namespace != testNamespace && ch.choose(2) == 0 {
		return withRunnerReservedFor(c)
	}
	return withRunnerReservedFor(newClaim("other-claim", testNamespace, testFlavor))
}

// claimConditions returns a generated Claimed condition slice covering Pending,
// Scheduled, Unclaimable, or absent conditions.
func claimConditions(ch propChooser) []metav1.Condition {
	switch ch.choose(5) {
	case 0, 1:
		return []metav1.Condition{{Type: "Claimed", Status: metav1.ConditionFalse, Reason: "Pending",
			Message: "Waiting for a matching runner to become available"}}
	case 2:
		return []metav1.Condition{{Type: "Claimed", Status: metav1.ConditionTrue, Reason: "Scheduled",
			Message: "Claimed"}}
	case 3:
		return []metav1.Condition{{Type: "Claimed", Status: metav1.ConditionFalse,
			Reason: "Unclaimable", Message: "Unclaimable"}}
	default:
		return nil
	}
}

// generateRunner builds a synthetic Runner fixture with randomized namespace,
// readiness, optional reservation, and resource flavors.
func generateRunner(ch propChooser, index int, c maykonfluxcidevv1alpha1.Claim) maykonfluxcidevv1alpha1.Runner {
	namespace := testNamespace
	if ch.choose(4) == 0 {
		namespace = propNamespaceOther
	}
	opts := []func(*maykonfluxcidevv1alpha1.Runner){readinessOption(ch)}
	if ch.choose(3) == 0 {
		opts = append(opts, reservationOption(ch, namespace, c))
	}
	return newRunner(fmt.Sprintf("runner-%02d", index), namespace, drawResourceKeys(ch), opts...)
}

// propCluster holds a generated set of Runners and a target Claim for oracle
// property and fuzz tests.
type propCluster struct {
	Runners []maykonfluxcidevv1alpha1.Runner
	Claim   maykonfluxcidevv1alpha1.Claim
}

// buildCluster constructs a propCluster with 1 to 12 Runners and a target Claim
// drawn from ch.
func buildCluster(ch propChooser) propCluster {
	flavor := propFlavors[ch.choose(len(propFlavors))]
	c := newClaim("prop-claim", testNamespace, flavor, withClaimConditions(claimConditions(ch)...))
	count := 1 + ch.choose(12)
	runners := make([]maykonfluxcidevv1alpha1.Runner, 0, count)
	for i := range count {
		runners = append(runners, generateRunner(ch, i, c))
	}
	return propCluster{Runners: runners, Claim: c}
}

// generateCluster deterministically generates a propCluster from seed.
func generateCluster(seed int64) propCluster {
	return buildCluster(seedChooser{source: newSeededRand(seed, propStream)})
}

// decodeCluster decodes a fuzzer byte slice into a propCluster via byteChooser.
func decodeCluster(data []byte) propCluster {
	return buildCluster(&byteChooser{data: data})
}
