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

type propChooser interface {
	choose(n int) int
}

type seedChooser struct {
	source *rand.Rand
}

func (ch seedChooser) choose(n int) int {
	if n <= 0 {
		return 0
	}
	return ch.source.IntN(n)
}

type byteChooser struct {
	data []byte
	pos  int
}

func (ch *byteChooser) choose(n int) int {
	if n <= 0 || len(ch.data) == 0 {
		return 0
	}
	b := ch.data[ch.pos%len(ch.data)]
	ch.pos++
	return int(b) % n
}

func pickName(ch propChooser, names []string) string {
	if len(names) == 0 {
		return ""
	}
	return names[ch.choose(len(names))]
}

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

const propNamespaceOther = "other-namespace"

var propResourceKeys = []string{"a", "b", "c"}

var propFlavors = []string{"a", "b", "c", "d"}

func drawResourceKeys(ch propChooser) []string {
	keys := make([]string, 0, len(propResourceKeys))
	for _, key := range propResourceKeys {
		if ch.choose(2) == 0 {
			keys = append(keys, key)
		}
	}
	return keys
}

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

func reservationOption(
	ch propChooser, namespace string, c maykonfluxcidevv1alpha1.Claim,
) func(*maykonfluxcidevv1alpha1.Runner) {
	if namespace != testNamespace && ch.choose(2) == 0 {
		return withRunnerReservedFor(c)
	}
	return withRunnerReservedFor(newClaim("other-claim", testNamespace, testFlavor))
}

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

type propCluster struct {
	Runners []maykonfluxcidevv1alpha1.Runner
	Claim   maykonfluxcidevv1alpha1.Claim
}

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

func generateCluster(seed int64) propCluster {
	return buildCluster(seedChooser{source: newSeededRand(seed, propStream)})
}

func decodeCluster(data []byte) propCluster {
	return buildCluster(&byteChooser{data: data})
}
