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

package indexer

import (
	"context"
	"errors"

	"github.com/go-logr/logr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	maykonfluxcidevv1alpha1 "github.com/konflux-ci/may/api/v1alpha1"
	"github.com/konflux-ci/may/pkg/claim"
	"github.com/konflux-ci/may/pkg/runner"
	unitutils "github.com/konflux-ci/may/test/unit-utils"
)

// These patterns pin the stable part of each panic message: the target type.
// They accept the current wording and the planned production fix, so this
// test-only change passes whether it merges before or after that fix.
const (
	runnerPanicPattern = `(?i)can not cast obj to runner`
	claimPanicPattern  = `(?i)can not cast obj to claim`
)

// SetupFieldIndexers verifies registration and extractor behavior for all field indexers.
var _ = Describe("SetupFieldIndexers", func() {
	var fieldIndexer *unitutils.RecordingFieldIndexer

	BeforeEach(func() {
		fieldIndexer = &unitutils.RecordingFieldIndexer{}
	})

	When("every indexer registers successfully", func() {
		BeforeEach(func() {
			Expect(SetupFieldIndexers(context.Background(), fieldIndexer, logr.Discard())).Should(Succeed())
		})

		It("should register all six field indexers", func() {
			// Registration order is not part of the contract; the six fields are a set.
			Expect(fieldIndexer.Fields()).Should(ConsistOf(
				runner.FieldStatusReady,
				runner.FieldIsStatusReady,
				runner.FieldSpecInUseBy,
				claim.FieldStatusConditionClaimed,
				runner.FieldSpecInUseByName,
				runner.FieldSpecInUseByNamespace,
			))
		})

		DescribeTable("registers the indexer for the expected object type",
			func(field string, expected client.Object) {
				Expect(fieldIndexer.ObjectFor(field)).Should(BeAssignableToTypeOf(expected))
			},
			Entry("Runner status reason", runner.FieldStatusReady, &maykonfluxcidevv1alpha1.Runner{}),
			Entry("Runner ready boolean", runner.FieldIsStatusReady, &maykonfluxcidevv1alpha1.Runner{}),
			Entry("Runner reservation", runner.FieldSpecInUseBy, &maykonfluxcidevv1alpha1.Runner{}),
			Entry("Claim condition", claim.FieldStatusConditionClaimed, &maykonfluxcidevv1alpha1.Claim{}),
			Entry("Runner reservation name", runner.FieldSpecInUseByName, &maykonfluxcidevv1alpha1.Runner{}),
			Entry("Runner reservation namespace", runner.FieldSpecInUseByNamespace, &maykonfluxcidevv1alpha1.Runner{}),
		)

		DescribeTable("panics naming the indexed type when the object is not that type",
			func(field, messagePattern string) {
				Expect(func() {
					fieldIndexer.Extractor(field)(&corev1.Pod{})
				}).Should(PanicWith(MatchRegexp(messagePattern)))
			},
			Entry("Runner status reason", runner.FieldStatusReady, runnerPanicPattern),
			Entry("Runner ready boolean", runner.FieldIsStatusReady, runnerPanicPattern),
			Entry("Runner reservation", runner.FieldSpecInUseBy, runnerPanicPattern),
			Entry("Claim condition", claim.FieldStatusConditionClaimed, claimPanicPattern),
			Entry("Runner reservation name", runner.FieldSpecInUseByName, runnerPanicPattern),
			Entry("Runner reservation namespace", runner.FieldSpecInUseByNamespace, runnerPanicPattern),
		)

		Describe("Runner status reason indexer", func() {
			DescribeTable("maps the Ready condition reason",
				func(r *maykonfluxcidevv1alpha1.Runner, expected []string) {
					expectIndexValues(fieldIndexer, runner.FieldStatusReady, r, expected)
				},
				Entry("Ready", runnerWithReadyCondition(metav1.ConditionTrue, runner.ConditionReasonReady),
					[]string{runner.ConditionReasonReady}),
				Entry("Initializing", runnerWithReadyCondition(metav1.ConditionFalse, runner.ConditionReasonInitializing),
					[]string{runner.ConditionReasonInitializing}),
				Entry("CleaningFailed", runnerWithReadyCondition(metav1.ConditionFalse, runner.ConditionReasonCleaningFailed),
					[]string{runner.ConditionReasonCleaningFailed}),
				Entry("Ready condition has no reason", runnerWithReadyCondition(metav1.ConditionFalse, ""),
					[]string{}),
				Entry("Ready condition is absent", &maykonfluxcidevv1alpha1.Runner{}, []string{}),
			)
		})

		Describe("Runner ready boolean indexer", func() {
			DescribeTable("maps the Ready condition status",
				func(r *maykonfluxcidevv1alpha1.Runner, expected []string) {
					expectIndexValues(fieldIndexer, runner.FieldIsStatusReady, r, expected)
				},
				Entry("Ready is true", runnerWithReadyCondition(metav1.ConditionTrue, runner.ConditionReasonReady),
					[]string{"true"}),
				Entry("Ready is false", runnerWithReadyCondition(metav1.ConditionFalse, runner.ConditionReasonCleaning),
					[]string{"false"}),
				Entry("Ready is unknown", runnerWithReadyCondition(metav1.ConditionUnknown, runner.ConditionReasonInitializing),
					[]string{"false"}),
				Entry("Ready condition is absent", &maykonfluxcidevv1alpha1.Runner{}, []string{"false"}),
			)
		})

		Describe("Runner reservation indexer", func() {
			DescribeTable("maps the reservation state",
				func(r *maykonfluxcidevv1alpha1.Runner, expected []string) {
					expectIndexValues(fieldIndexer, runner.FieldSpecInUseBy, r, expected)
				},
				Entry("claim name and namespace are set", runnerReservedBy("claim-a", "tenant-a"),
					[]string{runner.FieldSpecInUseByValueReserved}),
				Entry("InUseBy is nil", &maykonfluxcidevv1alpha1.Runner{},
					[]string{runner.FieldSpecInUseByValueNotReserved}),
				Entry("claim name is empty", runnerReservedBy("", "tenant-a"),
					[]string{runner.FieldSpecInUseByValueNotReserved}),
				Entry("claim namespace is empty", runnerReservedBy("claim-a", ""),
					[]string{runner.FieldSpecInUseByValueNotReserved}),
			)
		})

		Describe("Claim condition indexer", func() {
			DescribeTable("maps the Claimed condition reason",
				func(c *maykonfluxcidevv1alpha1.Claim, expected []string) {
					expectIndexValues(fieldIndexer, claim.FieldStatusConditionClaimed, c, expected)
				},
				Entry("Scheduled", claimWithReason(claim.ConditionReasonScheduled),
					[]string{claim.ConditionReasonScheduled}),
				Entry("Pending", claimWithReason(claim.ConditionReasonPending),
					[]string{claim.ConditionReasonPending}),
				Entry("Unclaimable", claimWithReason(claim.ConditionReasonUnclaimable),
					[]string{claim.ConditionReasonUnclaimable}),
				// The Claim indexer returns [""] for an absent or empty reason today, unlike
				// the Ready reason indexer. Pinned pending the KFLUXINFRA-3518 open question.
				Entry("Claimed condition is absent", &maykonfluxcidevv1alpha1.Claim{}, []string{""}),
				Entry("Claimed condition has an empty reason", claimWithReason(""), []string{""}),
			)
		})

		Describe("Runner reservation name indexer", func() {
			DescribeTable("maps the reservation claim name",
				func(r *maykonfluxcidevv1alpha1.Runner, expected []string) {
					expectIndexValues(fieldIndexer, runner.FieldSpecInUseByName, r, expected)
				},
				Entry("reserved", runnerReservedBy("claim-a", "tenant-a"), []string{"claim-a"}),
				Entry("not reserved", &maykonfluxcidevv1alpha1.Runner{}, []string{}),
			)
		})

		Describe("Runner reservation namespace indexer", func() {
			DescribeTable("maps the reservation claim namespace",
				func(r *maykonfluxcidevv1alpha1.Runner, expected []string) {
					expectIndexValues(fieldIndexer, runner.FieldSpecInUseByNamespace, r, expected)
				},
				Entry("reserved", runnerReservedBy("claim-a", "tenant-a"), []string{"tenant-a"}),
				Entry("not reserved", &maykonfluxcidevv1alpha1.Runner{}, []string{}),
			)
		})
	})

	When("a registration fails", func() {
		var registrationErr error

		BeforeEach(func() {
			registrationErr = errors.New("indexer registration failed")
			fieldIndexer.Err = registrationErr
		})

		DescribeTable("stops registering and returns the error",
			func(failAt int) {
				fieldIndexer.FailAt = failAt

				Expect(SetupFieldIndexers(context.Background(), fieldIndexer, logr.Discard())).
					Should(MatchError(registrationErr))
				Expect(fieldIndexer.Registrations).Should(HaveLen(failAt))
			},
			Entry("first indexer", 1),
			Entry("second indexer", 2),
			Entry("third indexer", 3),
			Entry("fourth indexer", 4),
			Entry("fifth indexer", 5),
			Entry("sixth indexer", 6),
		)
	})
})

// runnerWithReadyCondition returns a Runner with a single Ready condition.
func runnerWithReadyCondition(status metav1.ConditionStatus, reason string) *maykonfluxcidevv1alpha1.Runner {
	return &maykonfluxcidevv1alpha1.Runner{
		Status: maykonfluxcidevv1alpha1.RunnerStatus{
			Conditions: []metav1.Condition{{
				Type:   runner.ConditionTypeReady,
				Status: status,
				Reason: reason,
			}},
		},
	}
}

// runnerReservedBy returns a Runner reserved by the named Claim.
func runnerReservedBy(name, namespace string) *maykonfluxcidevv1alpha1.Runner {
	return &maykonfluxcidevv1alpha1.Runner{
		Spec: maykonfluxcidevv1alpha1.RunnerSpec{
			InUseBy: &maykonfluxcidevv1alpha1.ClaimReference{
				Name:      name,
				Namespace: namespace,
			},
		},
	}
}

// claimWithReason returns a Claim whose Claimed condition is false with the given reason.
func claimWithReason(reason string) *maykonfluxcidevv1alpha1.Claim {
	return &maykonfluxcidevv1alpha1.Claim{
		Status: maykonfluxcidevv1alpha1.ClaimStatus{
			Conditions: []metav1.Condition{{
				Type:   claim.ConditionTypeClaimed,
				Status: metav1.ConditionFalse,
				Reason: reason,
			}},
		},
	}
}

// expectIndexValues asserts that the extractor for field maps object to expected.
func expectIndexValues(
	fieldIndexer *unitutils.RecordingFieldIndexer,
	field string,
	object client.Object,
	expected []string,
) {
	GinkgoHelper()
	Expect(fieldIndexer.Extractor(field)(object)).Should(Equal(expected))
}
