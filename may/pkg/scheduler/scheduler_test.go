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
	"errors"
	"fmt"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	maykonfluxcidevv1alpha1 "github.com/konflux-ci/may/api/v1alpha1"
	"github.com/konflux-ci/may/pkg/claim"
	"github.com/konflux-ci/may/pkg/runner"
)

// normalizeTypeMeta clears TypeMeta on a Runner copy and returns it.
// It preserves Labels, Finalizers, ResourceVersion, Spec, and Status.
func normalizeTypeMeta(r maykonfluxcidevv1alpha1.Runner) maykonfluxcidevv1alpha1.Runner {
	// Clear TypeMeta to avoid comparison noise from scheme-applied values.
	r.TypeMeta = metav1.TypeMeta{}
	return r
}

// expectUnreserved asserts that the runner is not reserved for any claim. It also requires no finalizers and no
// pipeline label, so it is valid only for Runners that were seeded with neither.
func expectUnreserved(r maykonfluxcidevv1alpha1.Runner) {
	// Mark as helper so failure lines point to the caller.
	GinkgoHelper()
	// Spec.InUseBy must be nil for an unreserved runner.
	Expect(r.Spec.InUseBy).Should(BeNil())
	// No finalizers should remain on an unreserved runner.
	Expect(r.Finalizers).Should(BeEmpty())
	// The tekton pipeline label must not be present.
	Expect(r.Labels).ShouldNot(HaveKey(tektonPipelineLabel))
}

// expectNotSchedulerSentinel asserts that err matches none of the scheduler sentinels.
func expectNotSchedulerSentinel(err error) {
	// Mark as helper so failure lines point to the caller.
	GinkgoHelper()
	// None of the three scheduler classifiers should match.
	Expect(IsNoAvailableRunner(err)).Should(BeFalse())
	Expect(IsNoAvailableRunnerForFlavor(err)).Should(BeFalse())
	Expect(IsClaimNotSchedulable(err)).Should(BeFalse())
}

// expectUnwrappedSentinel asserts that err is the exact sentinel with the expected message.
func expectUnwrappedSentinel(err, sentinel error, exactMsg string) {
	// Mark as helper so failure lines point to the caller.
	GinkgoHelper()
	// Identity check ensures no wrapping.
	Expect(err).Should(BeIdenticalTo(sentinel))
	// Message must match the hand-typed literal.
	Expect(err).Should(MatchError(exactMsg))
}

// expectConflictDetails asserts err is a Kubernetes Conflict with non-nil Status Details.
func expectConflictDetails(err error) *metav1.StatusDetails {
	GinkgoHelper()
	Expect(apierrors.IsConflict(err)).Should(BeTrue())
	var statusErr apierrors.APIStatus
	Expect(errors.As(err, &statusErr)).Should(BeTrue())
	details := statusErr.Status().Details
	Expect(details).ShouldNot(BeNil())
	return details
}

// expectFlavorMissError asserts a wrapped ErrNoAvailableRunnerForFlavor result with no writes.
func expectFlavorMissError(
	got *maykonfluxcidevv1alpha1.Runner, err error, calls callCounts, expectedMsg string,
) {
	GinkgoHelper()
	Expect(got).Should(BeNil())
	Expect(errors.Is(err, ErrNoAvailableRunnerForFlavor)).Should(BeTrue())
	Expect(err).Should(MatchError(expectedMsg))
	Expect(IsNoAvailableRunnerForFlavor(err)).Should(BeTrue())
	Expect(IsNoAvailableRunner(err)).Should(BeFalse())
	Expect(IsClaimNotSchedulable(err)).Should(BeFalse())
	Expect(calls.writes()).Should(BeZero())
}

// Sentinel errors expose distinct messages and identities.
var _ = Describe("Sentinel errors", func() {
	When("inspecting the exported sentinel errors", func() {
		It("should expose exact, pairwise-distinct messages", func() {
			// Assert hand-typed literal messages.
			Expect(ErrNoAvailableRunner).Should(MatchError("no available runner"))
			Expect(ErrNoAvailableRunnerForFlavor).Should(MatchError("no available runner for flavor"))
			Expect(ErrClaimNotSchedulable).Should(MatchError("claim not schedulable"))
			// Assert pairwise distinct identity.
			Expect(ErrNoAvailableRunner).ShouldNot(BeIdenticalTo(ErrNoAvailableRunnerForFlavor))
			Expect(ErrNoAvailableRunner).ShouldNot(BeIdenticalTo(ErrClaimNotSchedulable))
			Expect(ErrNoAvailableRunnerForFlavor).ShouldNot(BeIdenticalTo(ErrClaimNotSchedulable))
		},
		)
	})
})

// Error classifiers distinguish scheduler sentinels from foreign errors.
var _ = Describe("Error classifiers", func() {
	// Shared setup values reused across table entries.
	unrelatedErr := errors.New("unrelated error")
	runnerGR := maykonfluxcidevv1alpha1.GroupVersion.WithResource("runners").GroupResource()
	conflictErr := apierrors.NewConflict(runnerGR, "runner-1", errors.New("modified"))

	When("classifying scheduler sentinels, wrapped errors, and foreign errors", func() {
		// Each classifier is checked against its own sentinel (plain, wrapped with %w once and twice, joined with
		// errors.Join), against the other two sentinels, against a foreign error, a Kubernetes Conflict and nil.
		DescribeTable("should report whether the error matches the classifier's sentinel",
			func(classify func(error) bool, targetErr error, expected bool) {
				// Invoke classifier and compare to expected bool.
				Expect(classify(targetErr)).Should(Equal(expected))
			},
			// IsNoAvailableRunner entries (own sentinel = ErrNoAvailableRunner).
			Entry("IsNoAvailableRunner: own sentinel", IsNoAvailableRunner, ErrNoAvailableRunner, true),
			Entry("IsNoAvailableRunner: wrapped once with %w", IsNoAvailableRunner,
				fmt.Errorf("wrap: %w", ErrNoAvailableRunner), true),
			Entry("IsNoAvailableRunner: wrapped twice with %w", IsNoAvailableRunner,
				fmt.Errorf("outer: %w", fmt.Errorf("inner: %w", ErrNoAvailableRunner)), true),
			Entry("IsNoAvailableRunner: joined with errors.Join", IsNoAvailableRunner,
				errors.Join(unrelatedErr, ErrNoAvailableRunner), true),
			Entry("IsNoAvailableRunner: ErrNoAvailableRunnerForFlavor", IsNoAvailableRunner,
				ErrNoAvailableRunnerForFlavor, false),
			Entry("IsNoAvailableRunner: ErrClaimNotSchedulable", IsNoAvailableRunner,
				ErrClaimNotSchedulable, false),
			Entry("IsNoAvailableRunner: unrelated error", IsNoAvailableRunner, unrelatedErr, false),
			Entry("IsNoAvailableRunner: Kubernetes Conflict", IsNoAvailableRunner, conflictErr, false),
			Entry("IsNoAvailableRunner: nil", IsNoAvailableRunner, nil, false),
			// IsNoAvailableRunnerForFlavor entries.
			Entry("IsNoAvailableRunnerForFlavor: own sentinel", IsNoAvailableRunnerForFlavor,
				ErrNoAvailableRunnerForFlavor, true),
			Entry("IsNoAvailableRunnerForFlavor: wrapped once with %w", IsNoAvailableRunnerForFlavor,
				fmt.Errorf("wrap: %w", ErrNoAvailableRunnerForFlavor), true),
			Entry("IsNoAvailableRunnerForFlavor: wrapped twice with %w", IsNoAvailableRunnerForFlavor,
				fmt.Errorf("outer: %w", fmt.Errorf("inner: %w", ErrNoAvailableRunnerForFlavor)), true),
			Entry("IsNoAvailableRunnerForFlavor: joined with errors.Join", IsNoAvailableRunnerForFlavor,
				errors.Join(unrelatedErr, ErrNoAvailableRunnerForFlavor), true),
			Entry("IsNoAvailableRunnerForFlavor: ErrNoAvailableRunner", IsNoAvailableRunnerForFlavor,
				ErrNoAvailableRunner, false),
			Entry("IsNoAvailableRunnerForFlavor: ErrClaimNotSchedulable", IsNoAvailableRunnerForFlavor,
				ErrClaimNotSchedulable, false),
			Entry("IsNoAvailableRunnerForFlavor: unrelated error", IsNoAvailableRunnerForFlavor,
				unrelatedErr, false),
			Entry("IsNoAvailableRunnerForFlavor: Kubernetes Conflict", IsNoAvailableRunnerForFlavor,
				conflictErr, false),
			Entry("IsNoAvailableRunnerForFlavor: nil", IsNoAvailableRunnerForFlavor, nil, false),
			// IsClaimNotSchedulable entries.
			Entry("IsClaimNotSchedulable: own sentinel", IsClaimNotSchedulable,
				ErrClaimNotSchedulable, true),
			Entry("IsClaimNotSchedulable: wrapped once with %w", IsClaimNotSchedulable,
				fmt.Errorf("wrap: %w", ErrClaimNotSchedulable), true),
			Entry("IsClaimNotSchedulable: wrapped twice with %w", IsClaimNotSchedulable,
				fmt.Errorf("outer: %w", fmt.Errorf("inner: %w", ErrClaimNotSchedulable)), true),
			Entry("IsClaimNotSchedulable: joined with errors.Join", IsClaimNotSchedulable,
				errors.Join(unrelatedErr, ErrClaimNotSchedulable), true),
			Entry("IsClaimNotSchedulable: ErrNoAvailableRunner", IsClaimNotSchedulable,
				ErrNoAvailableRunner, false),
			Entry("IsClaimNotSchedulable: ErrNoAvailableRunnerForFlavor", IsClaimNotSchedulable,
				ErrNoAvailableRunnerForFlavor, false),
			Entry("IsClaimNotSchedulable: unrelated error", IsClaimNotSchedulable, unrelatedErr, false),
			Entry("IsClaimNotSchedulable: Kubernetes Conflict", IsClaimNotSchedulable, conflictErr, false),
			Entry("IsClaimNotSchedulable: nil", IsClaimNotSchedulable, nil, false),
		)
	})
})

// Schedule covers Scheduler.Schedule: which Runner a pending Claim receives, when it fails, and what it writes.
// Specs build a fixture with newFixture, call Schedule, and check the returned Runner, the error and its
// classifiers, the recorded client calls, and the persisted state read back through the same client.
// The scheduler takes the first matching Runner in the client's List order. The fake client returns Runners
// ordered by namespace, then name, so specs that assert which Runner is "first" depend on that fake behavior,
// not on an ordering the scheduler enforces.
var _ = Describe("Schedule", func() {
	// Schedule accepts only a Claim whose Claimed condition is False with reason Pending (claim.IsPending).
	// Each entry fails that test differently. The pending check runs before any client call, so the spec asserts
	// zero calls, not just zero writes. The expected Runner state is read from a second, identically seeded
	// fake client so the fixture's counters see only Schedule's calls.
	When("the Claim is not pending", func() {
		DescribeTable("should return unwrapped ErrClaimNotSchedulable with zero client calls and leave the Runner untouched",
			func(ctx SpecContext, conds []metav1.Condition) {
				// Seed a single runner.
				seeded := newRunner("runner-1", testNamespace, []string{testFlavor})
				// Capture isolated baseline before touching fixture.
				before := getRunner(ctx, newFakeClient(ctx, seeded.DeepCopy()), seeded.Name, seeded.Namespace)
				// Create fixture with runner.
				fx := newFixture(ctx, testNamespace, interceptor.Funcs{}, seeded.DeepCopy())
				// Build claim with provided conditions.
				c := newClaim("claim-1", "tenant-a", testFlavor, withClaimConditions(conds...))
				// Attempt scheduling.
				got, err := fx.sched.Schedule(ctx, c)
				// Capture calls immediately after Schedule.
				calls := fx.calls()
				// Assert nil result and unwrapped sentinel.
				Expect(got).Should(BeNil())
				expectUnwrappedSentinel(err, ErrClaimNotSchedulable, "claim not schedulable")
				Expect(IsClaimNotSchedulable(err)).Should(BeTrue())
				Expect(IsNoAvailableRunner(err)).Should(BeFalse())
				Expect(IsNoAvailableRunnerForFlavor(err)).Should(BeFalse())
				Expect(calls).Should(Equal(callCounts{}))
				// Runner must remain byte-identical.
				after := getRunner(ctx, fx.cli, seeded.Name, seeded.Namespace)
				Expect(after).Should(Equal(before))
			},
			Entry("has no conditions", nil),
			Entry("is already Scheduled", []metav1.Condition{{
				Type: claim.ConditionTypeClaimed, Status: metav1.ConditionTrue,
				Reason: claim.ConditionReasonScheduled,
			}}),
			Entry("is Unclaimable", []metav1.Condition{{
				Type: claim.ConditionTypeClaimed, Status: metav1.ConditionFalse,
				Reason: claim.ConditionReasonUnclaimable,
			}}),
			Entry("has Claimed=False with an unknown reason", []metav1.Condition{{
				Type: claim.ConditionTypeClaimed, Status: metav1.ConditionFalse, Reason: "UnknownReason",
			}}),
			Entry("has Claimed=Unknown with reason Pending", []metav1.Condition{{
				Type: claim.ConditionTypeClaimed, Status: metav1.ConditionUnknown,
				Reason: claim.ConditionReasonPending,
			}}),
			Entry("has a Pending condition of another type", []metav1.Condition{{
				Type: "Other", Status: metav1.ConditionFalse, Reason: claim.ConditionReasonPending,
			}}),
		)
	})

	// Schedule lists twice when no Runner is reserved for the Claim: first for a Runner already reserved for it,
	// then for free Ready Runners. callIndex selects which List fails. The error is returned as is, not wrapped
	// in a scheduler sentinel, and nothing is written.
	When("a client List call fails", func() {
		DescribeTable("should return the injected error without issuing any write",
			func(ctx SpecContext, callIndex int, msg string) {
				// Seed runner and claim.
				seeded := newRunner("runner-1", testNamespace, []string{testFlavor})
				c := newClaim("claim-1", "tenant-a", testFlavor, withClaimPipeline("build-pipeline"))
				injected := errors.New(msg)
				fx := newFixture(ctx, testNamespace, failingListFuncs(callIndex, injected), &seeded)
				got, err := fx.sched.Schedule(ctx, c)
				calls := fx.calls()
				Expect(got).Should(BeNil())
				Expect(err).Should(HaveOccurred())
				Expect(errors.Is(err, injected)).Should(BeTrue())
				Expect(err).Should(MatchError(ContainSubstring(msg)))
				expectNotSchedulerSentinel(err)
				Expect(calls.writes()).Should(BeZero())
				persisted := getRunner(ctx, fx.cli, "runner-1", testNamespace)
				expectUnreserved(persisted)
			},
			Entry("on the reserved-lookup List (1st call)", 1, "reserved lookup failed"),
			Entry("on the free-runner List (2nd call)", 2, "free runner list failed"),
		)
	})

	When("no Runners exist in the cluster", func() {
		It("should return unwrapped ErrNoAvailableRunner without writing", func(ctx SpecContext) {
			fx := newFixture(ctx, testNamespace, interceptor.Funcs{})
			c := newClaim("claim-1", "tenant-a", testFlavor, withClaimPipeline("build-pipeline"))
			got, err := fx.sched.Schedule(ctx, c)
			calls := fx.calls()
			Expect(got).Should(BeNil())
			expectUnwrappedSentinel(err, ErrNoAvailableRunner, "no available runner")
			Expect(IsNoAvailableRunner(err)).Should(BeTrue())
			Expect(IsNoAvailableRunnerForFlavor(err)).Should(BeFalse())
			Expect(IsClaimNotSchedulable(err)).Should(BeFalse())
			Expect(calls.writes()).Should(BeZero())
		})
	})

	// The error message ends with the requested flavor, so the empty flavor leaves a trailing space after "for".
	// The trailing space is not a typo. It is the sound of an empty flavor.
	When("free Ready Runners exist but none offers the requested flavor", func() {
		DescribeTable("should return wrapped ErrNoAvailableRunnerForFlavor naming the flavor without writing",
			func(ctx SpecContext, flavor, expectedMsg string) {
				// Seed runners with non-matching flavors.
				r1 := newRunner("runner-1", testNamespace, []string{"amd64"})
				r2 := newRunner("runner-2", testNamespace, []string{"ppc64le"})
				fx := newFixture(ctx, testNamespace, interceptor.Funcs{}, &r1, &r2)
				c := newClaim("claim-1", "tenant-a", flavor, withClaimPipeline("build-pipeline"))
				got, err := fx.sched.Schedule(ctx, c)
				calls := fx.calls()
				expectFlavorMissError(got, err, calls, expectedMsg)
				expectUnreserved(getRunner(ctx, fx.cli, "runner-1", testNamespace))
				expectUnreserved(getRunner(ctx, fx.cli, "runner-2", testNamespace))
			},
			Entry("standard flavor arm64", "arm64", "no available runner for flavor arm64"),
			Entry("flavor with dots and dashes", "linux.big-1", "no available runner for flavor linux.big-1"),
			Entry("empty flavor", "", "no available runner for flavor "),
		)
	})

	// Schedule returns the Update error as is and leaves the Runner unreserved. Most entries inject an error
	// value. The "real stale resourceVersion" entry instead modifies the stored Runner between List and Update
	// (staleRunnerFuncs), so the Conflict comes from the fake client's own resourceVersion check; its
	// expectStaleBump flag asserts that the competing write is what remains persisted.
	When("updating the chosen Runner fails", func() {
		runnerGR := maykonfluxcidevv1alpha1.GroupVersion.WithResource("runners").GroupResource()
		genericErr := errors.New("update transport failed")
		conflictErr := apierrors.NewConflict(runnerGR, "runner-1", errors.New("rv mismatch"))
		notFoundErr := apierrors.NewNotFound(runnerGR, "runner-1")
		forbiddenErr := apierrors.NewForbidden(runnerGR, "runner-1", errors.New("rbac denied"))

		DescribeTable("should return nil Runner, propagate the error, and leave the Runner unreserved",
			func(ctx SpecContext, buildFuncs func() interceptor.Funcs, checkErr func(error), expectStaleBump bool) {
				candidate := newRunner("runner-1", testNamespace, []string{testFlavor})
				c := newClaim("claim-1", "tenant-a", testFlavor, withClaimPipeline("build-pipeline"))
				fx := newFixture(ctx, testNamespace, buildFuncs(), &candidate)
				got, err := fx.sched.Schedule(ctx, c)
				Expect(got).Should(BeNil())
				Expect(err).Should(HaveOccurred())
				checkErr(err)
				expectNotSchedulerSentinel(err)
				persisted := getRunner(ctx, fx.cli, "runner-1", testNamespace)
				expectUnreserved(persisted)
				if expectStaleBump {
					Expect(persisted.Annotations).Should(HaveKeyWithValue(staleBumpAnnotation, "1"))
				}
			},
			Entry("generic injected Update error",
				func() interceptor.Funcs { return failingUpdateFuncs(genericErr) },
				func(err error) {
					Expect(errors.Is(err, genericErr)).Should(BeTrue())
					Expect(err).Should(MatchError(ContainSubstring("update transport failed")))
				},
				false,
			),
			Entry("injected apierrors.NewConflict",
				func() interceptor.Funcs { return failingUpdateFuncs(conflictErr) },
				func(err error) {
					Expect(errors.Is(err, conflictErr)).Should(BeTrue())
					Expect(expectConflictDetails(err).Name).Should(Equal("runner-1"))
				},
				false,
			),
			Entry("real stale resourceVersion Conflict",
				staleRunnerFuncs,
				func(err error) {
					Expect(expectConflictDetails(err).Name).Should(Equal("runner-1"))
				},
				true,
			),
			Entry("injected apierrors.NewNotFound",
				func() interceptor.Funcs { return failingUpdateFuncs(notFoundErr) },
				func(err error) {
					Expect(errors.Is(err, notFoundErr)).Should(BeTrue())
					Expect(apierrors.IsNotFound(err)).Should(BeTrue())
				},
				false,
			),
			Entry("injected apierrors.NewForbidden",
				func() interceptor.Funcs { return failingUpdateFuncs(forbiddenErr) },
				func(err error) {
					Expect(errors.Is(err, forbiddenErr)).Should(BeTrue())
					Expect(apierrors.IsForbidden(err)).Should(BeTrue())
				},
				false,
			),
		)
	})

	// Only the chosen Runner may change: the other, identical Runner is compared before and after Schedule.
	When("a matching free Ready Runner exists", func() {
		It(
			"should reserve and persist the Runner, advance resourceVersion, "+
				"preserve status, and leave other Runners untouched",
			func(ctx SpecContext) {
				target := newRunner("runner-match", testNamespace, []string{testFlavor})
				other := newRunner("runner-other", testNamespace, []string{testFlavor})
				baseCli := newFakeClient(ctx, target.DeepCopy(), other.DeepCopy())
				targetBefore := getRunner(ctx, baseCli, "runner-match", testNamespace)
				otherBefore := getRunner(ctx, baseCli, "runner-other", testNamespace)
				fx := newFixture(ctx, testNamespace, interceptor.Funcs{}, other.DeepCopy(), target.DeepCopy())
				c := newClaim("claim-1", "tenant-a", testFlavor, withClaimPipeline("build-pipeline"))
				By("scheduling the pending Claim")
				got, err := fx.sched.Schedule(ctx, c)
				calls := fx.calls()
				Expect(err).ShouldNot(HaveOccurred())
				Expect(got).ShouldNot(BeNil())
				Expect(calls.Update).Should(Equal(1))
				Expect(calls.SubResourceUpdate).Should(BeZero())
				By("verifying persisted reservation metadata and returned object deep equality")
				persisted := getRunner(ctx, fx.cli, "runner-match", testNamespace)
				Expect(persisted.Spec.InUseBy).Should(Equal(&maykonfluxcidevv1alpha1.ClaimReference{
					Name: "claim-1", Namespace: "tenant-a",
				}))
				Expect(persisted.Finalizers).Should(ContainElement("may.konflux-ci.dev/reservation-controller"))
				Expect(persisted.Labels).Should(HaveKeyWithValue("tekton.dev/pipeline", "build-pipeline"))
				Expect(persisted.ResourceVersion).ShouldNot(BeEmpty())
				Expect(persisted.ResourceVersion).ShouldNot(Equal(targetBefore.ResourceVersion))
				Expect(persisted.Status.Conditions).Should(Equal(targetBefore.Status.Conditions))
				Expect(normalizeTypeMeta(*got)).Should(Equal(normalizeTypeMeta(persisted)))
				By("verifying every other Runner is untouched")
				otherAfter := getRunner(ctx, fx.cli, "runner-other", testNamespace)
				Expect(otherAfter).Should(Equal(otherBefore))
			},
		)
	})

	// runner.SetInUseBy mirrors the Claim's pipeline label onto the Runner: the label is copied when the Claim
	// has the key and removed from the Runner when it does not. Unrelated Runner labels are kept.
	When("the Claim has no pipeline label", func() {
		It("should reserve the Runner with no pipeline label when the Runner has none", func(ctx SpecContext) {
			r := newRunner("runner-1", testNamespace, []string{testFlavor})
			c := newClaim("claim-1", "tenant-a", testFlavor)
			fx := newFixture(ctx, testNamespace, interceptor.Funcs{}, &r)
			got, err := fx.sched.Schedule(ctx, c)
			Expect(err).ShouldNot(HaveOccurred())
			Expect(got).ShouldNot(BeNil())
			Expect(got.Labels).ShouldNot(HaveKey("tekton.dev/pipeline"))
			persisted := getRunner(ctx, fx.cli, "runner-1", testNamespace)
			Expect(persisted.Labels).ShouldNot(HaveKey("tekton.dev/pipeline"))
			Expect(persisted.Spec.InUseBy).Should(Equal(&maykonfluxcidevv1alpha1.ClaimReference{
				Name: "claim-1", Namespace: "tenant-a",
			}))
			Expect(persisted.Finalizers).Should(ContainElement("may.konflux-ci.dev/reservation-controller"))
		})

		It("should remove a stale pipeline label from the Runner while keeping unrelated labels", func(ctx SpecContext) {
			r := newRunner("runner-1", testNamespace, []string{testFlavor},
				withRunnerLabels(map[string]string{tektonPipelineLabel: "stale-pipeline", "app": "may"}))
			c := newClaim("claim-1", "tenant-a", testFlavor)
			fx := newFixture(ctx, testNamespace, interceptor.Funcs{}, &r)
			got, err := fx.sched.Schedule(ctx, c)
			Expect(err).ShouldNot(HaveOccurred())
			Expect(got).ShouldNot(BeNil())
			persisted := getRunner(ctx, fx.cli, "runner-1", testNamespace)
			for _, labels := range []map[string]string{got.Labels, persisted.Labels} {
				Expect(labels).ShouldNot(HaveKey("tekton.dev/pipeline"))
				Expect(labels).Should(HaveKeyWithValue("app", "may"))
			}
		})
	})

	// The presence of the label key decides, not a non-empty value, so an empty value is copied as is.
	When("the Claim carries an empty pipeline label", func() {
		It("should retain the pipeline label key with an empty value on the reserved Runner", func(ctx SpecContext) {
			r := newRunner("runner-1", testNamespace, []string{testFlavor},
				withRunnerLabels(map[string]string{tektonPipelineLabel: "stale-pipeline"}))
			c := newClaim("claim-1", "tenant-a", testFlavor, withClaimPipeline(""))
			fx := newFixture(ctx, testNamespace, interceptor.Funcs{}, &r)
			got, err := fx.sched.Schedule(ctx, c)
			Expect(err).ShouldNot(HaveOccurred())
			Expect(got).ShouldNot(BeNil())
			persisted := getRunner(ctx, fx.cli, "runner-1", testNamespace)
			for _, labels := range []map[string]string{got.Labels, persisted.Labels} {
				Expect(labels).Should(HaveKeyWithValue("tekton.dev/pipeline", ""))
			}
		})
	})

	// The returned Runner must not share label or resource maps with the Claim or with stored state, so later
	// mutation by the caller cannot change either.
	When("caller mutates maps after Schedule succeeds", func() {
		var (
			fx  *schedulerFixture
			c   maykonfluxcidevv1alpha1.Claim
			got *maykonfluxcidevv1alpha1.Runner
		)
		BeforeEach(func(ctx SpecContext) {
			r := newRunner("runner-a", testNamespace, []string{testFlavor},
				withRunnerLabels(map[string]string{"existing": "keep"}))
			c = newClaim("claim-1", "tenant-a", testFlavor, withClaimPipeline("build-pipeline"))
			fx = newFixture(ctx, testNamespace, interceptor.Funcs{}, &r)
			var err error
			got, err = fx.sched.Schedule(ctx, c)
			Expect(err).ShouldNot(HaveOccurred())
			Expect(got).ShouldNot(BeNil())
		})
		It("should not change the returned Runner labels when the Claim label map is mutated", func(ctx SpecContext) {
			By("mutating the Claim label map after Schedule returns")
			c.Labels[tektonPipelineLabel] = "mutated-pipeline"
			c.Labels["extra"] = "claim-only"
			expected := map[string]string{"existing": "keep", "tekton.dev/pipeline": "build-pipeline"}
			Expect(got.Labels).Should(Equal(expected))
			Expect(getRunner(ctx, fx.cli, "runner-a", testNamespace).Labels).Should(Equal(expected))
		})
		It(
			"should not change the persisted Runner when the returned Runner labels or resources are mutated",
			func(ctx SpecContext) {
				By("mutating Labels and Spec.Resources on the returned Runner")
				got.Labels[tektonPipelineLabel] = "corrupted-pipeline"
				got.Labels["injected"] = "bad"
				delete(got.Spec.Resources, corev1.ResourceName(testFlavor))
				got.Spec.Resources[corev1.ResourceName("injected-flavor")] = resource.MustParse("1")
				persisted := getRunner(ctx, fx.cli, "runner-a", testNamespace)
				Expect(persisted.Labels).Should(Equal(map[string]string{
					"existing": "keep", "tekton.dev/pipeline": "build-pipeline",
				}))
				Expect(persisted.Spec.Resources).Should(HaveLen(1))
				Expect(persisted.Spec.Resources).Should(
					HaveKeyWithValue(corev1.ResourceName(testFlavor), resource.MustParse("1")),
				)
				Expect(persisted.Spec.Resources).ShouldNot(HaveKey(corev1.ResourceName("injected-flavor")))
			},
		)
	})

	// The second call finds the Runner already reserved for the Claim, so it writes nothing and does not reserve
	// a second Runner.
	When("Schedule is called a second time for the same Claim", func() {
		It("should return the same Runner without another Update and leave other free Runners unreserved",
			func(ctx SpecContext) {
				r1 := newRunner("runner-1", testNamespace, []string{testFlavor})
				r2 := newRunner("runner-2", testNamespace, []string{testFlavor})
				r3 := newRunner("runner-3", testNamespace, []string{testFlavor})
				c := newClaim("claim-idempotent", "tenant-a", testFlavor, withClaimPipeline("ci-pipeline"))
				fx := newFixture(ctx, testNamespace, interceptor.Funcs{}, &r1, &r2, &r3)
				By("scheduling the Claim the first time")
				first, err := fx.sched.Schedule(ctx, c)
				afterFirst := fx.calls()
				Expect(err).ShouldNot(HaveOccurred())
				Expect(first).ShouldNot(BeNil())
				Expect(afterFirst.Update).Should(Equal(1))
				By("scheduling the same Claim a second time")
				second, err := fx.sched.Schedule(ctx, c)
				afterSecond := fx.calls()
				Expect(err).ShouldNot(HaveOccurred())
				Expect(second).ShouldNot(BeNil())
				Expect(afterSecond.Update).Should(Equal(afterFirst.Update))
				Expect(afterSecond.writes()).Should(Equal(afterFirst.writes()))
				Expect(normalizeTypeMeta(*second)).Should(Equal(normalizeTypeMeta(*first)))
				Expect(reservedRunnerNames(ctx, fx.cli, c)).Should(Equal([]string{first.Name}))
				for _, name := range []string{"runner-1", "runner-2", "runner-3"} {
					if name != first.Name {
						expectUnreserved(getRunner(ctx, fx.cli, name, testNamespace))
					}
				}
			},
		)
	})

	// A Runner matches a Claim when the Claim's flavor is any key of spec.resources.
	When("a single free Runner offers multiple resource keys", func() {
		DescribeTable("should reserve the Runner for any offered flavor",
			func(ctx SpecContext, flavor string) {
				r := newRunner("runner-multi", testNamespace, []string{"arm64", "amd64", "ppc64le"})
				fx := newFixture(ctx, testNamespace, interceptor.Funcs{}, &r)
				c := newClaim("claim-multi", "tenant-a", flavor)
				got, err := fx.sched.Schedule(ctx, c)
				Expect(err).ShouldNot(HaveOccurred())
				Expect(got).ShouldNot(BeNil())
				Expect(got.Name).Should(Equal("runner-multi"))
				persisted := getRunner(ctx, fx.cli, "runner-multi", testNamespace)
				Expect(persisted.Spec.InUseBy).Should(Equal(&maykonfluxcidevv1alpha1.ClaimReference{
					Name: "claim-multi", Namespace: "tenant-a",
				}))
				Expect(persisted.Finalizers).Should(ContainElement("may.konflux-ci.dev/reservation-controller"))
			},
			Entry("arm64", "arm64"),
			Entry("amd64", "amd64"),
			Entry("ppc64le", "ppc64le"),
		)
	})

	// The scheduler picks the first matching Runner in List order, which for the fake client is name order.
	// The non-matching Runner sorts first and the Runners are seeded out of name order, to show that neither
	// seed order nor a leading non-match changes the result.
	When("multiple free Runners exist with identical key sets", func() {
		It("should skip non-matching Runners ahead of a match and reserve the first matching Runner in name order",
			func(ctx SpecContext) {
				nonMatch := newRunner("runner-01", testNamespace, []string{"amd64"})
				firstMatch := newRunner("runner-02", testNamespace, []string{testFlavor})
				secondMatch := newRunner("runner-03", testNamespace, []string{testFlavor})
				fx := newFixture(ctx, testNamespace, interceptor.Funcs{}, &secondMatch, &nonMatch, &firstMatch)
				c := newClaim("claim-fit", "tenant-a", testFlavor)
				got, err := fx.sched.Schedule(ctx, c)
				Expect(err).ShouldNot(HaveOccurred())
				Expect(got).ShouldNot(BeNil())
				Expect(got.Name).Should(Equal("runner-02"))
				Expect(reservedRunnerNames(ctx, fx.cli, c)).Should(Equal([]string{"runner-02"}))
				expectUnreserved(getRunner(ctx, fx.cli, "runner-01", testNamespace))
				expectUnreserved(getRunner(ctx, fx.cli, "runner-03", testNamespace))
			},
		)
	})

	// Matching is an exact, case-sensitive comparison of the Claim's flavor with the keys of spec.resources.
	// The scheduler does not read the Runner's spec.flavor, in either direction.
	When("matching a Claim flavor against Runner resources", func() {
		DescribeTable("should reject case/substring mismatches and Runners matching only spec.flavor",
			func(ctx SpecContext, claimFlavor, runnerKey, runnerSpecFlavor, expectedMsg string) {
				r := newRunner("runner-1", testNamespace, []string{runnerKey}, withRunnerFlavor(runnerSpecFlavor))
				c := newClaim("claim-mismatch", "tenant-a", claimFlavor)
				fx := newFixture(ctx, testNamespace, interceptor.Funcs{}, &r)
				got, err := fx.sched.Schedule(ctx, c)
				calls := fx.calls()
				expectFlavorMissError(got, err, calls, expectedMsg)
				expectUnreserved(getRunner(ctx, fx.cli, "runner-1", testNamespace))
			},
			Entry("case mismatch: ARM64 vs arm64", "ARM64", "arm64", "arm64",
				"no available runner for flavor ARM64"),
			Entry("prefix mismatch: arm vs arm64", "arm", "arm64", "arm64",
				"no available runner for flavor arm"),
			Entry("extended key mismatch: arm64 vs arm64-x", "arm64", "arm64-x", "arm64-x",
				"no available runner for flavor arm64"),
			Entry("spec.flavor matches arm64 but resource key is amd64", "arm64", "amd64", "arm64",
				"no available runner for flavor arm64"),
		)
		It("should reserve a Runner whose resource key matches even when spec.flavor differs",
			func(ctx SpecContext) {
				r := newRunner("runner-1", testNamespace, []string{"arm64"}, withRunnerFlavor("amd64"))
				c := newClaim("claim-flavor", "tenant-a", "arm64", withClaimPipeline("build-pipeline"))
				fx := newFixture(ctx, testNamespace, interceptor.Funcs{}, &r)
				got, err := fx.sched.Schedule(ctx, c)
				Expect(err).ShouldNot(HaveOccurred())
				Expect(got).ShouldNot(BeNil())
				Expect(got.Name).Should(Equal("runner-1"))
				Expect(got.Spec.Flavor).Should(Equal("amd64"))
				persisted := getRunner(ctx, fx.cli, "runner-1", testNamespace)
				Expect(persisted.Spec.InUseBy).Should(Equal(&maykonfluxcidevv1alpha1.ClaimReference{
					Name: "claim-flavor", Namespace: "tenant-a",
				}))
				Expect(persisted.Finalizers).Should(ContainElement("may.konflux-ci.dev/reservation-controller"))
				Expect(persisted.Labels).Should(HaveKeyWithValue("tekton.dev/pipeline", "build-pipeline"))
			})
	})

	// Scans past 500 candidates to reach the only match, which is last in the fake client's name order.
	// Think of the milk in a supermarket: always at the back, and everything else gets walked past first.
	When("500 free Runners exist and only the last matches", func() {
		It("should find and reserve the last Runner", func(ctx SpecContext) {
			objs := make([]client.Object, 0, 500)
			for i := range 500 {
				keys := []string{"amd64"}
				if i == 499 {
					keys = []string{testFlavor}
				}
				r := newRunner(fmt.Sprintf("runner-%03d", i), testNamespace, keys)
				objs = append(objs, &r)
			}
			fx := newFixture(ctx, testNamespace, interceptor.Funcs{}, objs...)
			c := newClaim("claim-500", "tenant-a", testFlavor)
			got, err := fx.sched.Schedule(ctx, c)
			Expect(err).ShouldNot(HaveOccurred())
			Expect(got).ShouldNot(BeNil())
			Expect(got.Name).Should(Equal("runner-499"))
			Expect(reservedRunnerNames(ctx, fx.cli, c)).Should(Equal([]string{"runner-499"}))
			persisted := getRunner(ctx, fx.cli, "runner-499", testNamespace)
			Expect(persisted.Spec.InUseBy).Should(Equal(&maykonfluxcidevv1alpha1.ClaimReference{
				Name: "claim-500", Namespace: "tenant-a",
			}))
			Expect(persisted.Finalizers).Should(ContainElement("may.konflux-ci.dev/reservation-controller"))
		})
	})

	// A Runner is a scheduling candidate only if it is in the scheduler's namespace, has Ready=True, and is not
	// reserved. Each entry breaks one of these conditions, so the free list is empty and the scheduler returns
	// ErrNoAvailableRunner rather than the flavor error. The two reserved entries also show that an existing
	// reservation is matched on both Claim name and namespace. Entry Runners are built when the tree is
	// constructed, before any spec runs.
	When("only an ineligible Runner exists", func() {
		DescribeTable("should return unwrapped ErrNoAvailableRunner without modifying the Runner",
			func(ctx SpecContext, ineligible maykonfluxcidevv1alpha1.Runner) {
				c := newClaim("claim-1", "tenant-a", testFlavor, withClaimPipeline("build-pipeline"))
				fx := newFixture(ctx, testNamespace, interceptor.Funcs{}, &ineligible)
				got, err := fx.sched.Schedule(ctx, c)
				calls := fx.calls()
				Expect(got).Should(BeNil())
				expectUnwrappedSentinel(err, ErrNoAvailableRunner, "no available runner")
				Expect(IsNoAvailableRunner(err)).Should(BeTrue())
				Expect(IsNoAvailableRunnerForFlavor(err)).Should(BeFalse())
				Expect(IsClaimNotSchedulable(err)).Should(BeFalse())
				Expect(calls.writes()).Should(BeZero())
				persisted := getRunner(ctx, fx.cli, ineligible.Name, ineligible.Namespace)
				Expect(persisted.Spec).Should(Equal(ineligible.Spec))
				Expect(persisted.Status).Should(Equal(ineligible.Status))
				Expect(persisted.Finalizers).Should(Equal(ineligible.Finalizers))
				Expect(persisted.Labels).Should(Equal(ineligible.Labels))
			},
			Entry("Ready=False with reason Initializing",
				newRunner("runner-1", testNamespace, []string{testFlavor},
					withRunnerReadyCondition(metav1.ConditionFalse, runner.ConditionReasonInitializing))),
			Entry("Ready=False with reason Cleaning",
				newRunner("runner-1", testNamespace, []string{testFlavor},
					withRunnerReadyCondition(metav1.ConditionFalse, runner.ConditionReasonCleaning))),
			Entry("Ready=False with reason InitializationFailed",
				newRunner("runner-1", testNamespace, []string{testFlavor},
					withRunnerReadyCondition(metav1.ConditionFalse, runner.ConditionReasonInitializationFailed))),
			Entry("Ready=False with reason CleaningFailed",
				newRunner("runner-1", testNamespace, []string{testFlavor},
					withRunnerReadyCondition(metav1.ConditionFalse, runner.ConditionReasonCleaningFailed))),
			Entry("Ready=Unknown with reason Ready",
				newRunner("runner-1", testNamespace, []string{testFlavor},
					withRunnerReadyCondition(metav1.ConditionUnknown, runner.ConditionReasonReady))),
			Entry("no Ready condition",
				newRunner("runner-1", testNamespace, []string{testFlavor}, withoutRunnerReadyCondition())),
			Entry("reserved for another Claim in the same namespace",
				newRunner("runner-1", testNamespace, []string{testFlavor},
					withRunnerReservedFor(
						newClaim("other-claim", "tenant-a", testFlavor, withClaimPipeline("other-pipeline"))))),
			Entry("reserved for a same-named Claim in another namespace",
				newRunner("runner-1", testNamespace, []string{testFlavor},
					withRunnerReservedFor(
						newClaim("claim-1", "tenant-b", testFlavor, withClaimPipeline("other-pipeline"))))),
			Entry("matching free Ready Runner in another namespace",
				newRunner("runner-1", "other-ns", []string{testFlavor})),
		)
	})

	// An empty namespace removes the namespace filter from the Runner lists. The fake client returns Runners
	// ordered by namespace, then name.
	When("the scheduler namespace is empty", func() {
		It("should reserve a free Runner from any namespace", func(ctx SpecContext) {
			r := newRunner("runner-remote", "other-ns", []string{testFlavor})
			fx := newFixture(ctx, "", interceptor.Funcs{}, &r)
			c := newClaim("claim-cluster", "tenant-a", testFlavor)
			got, err := fx.sched.Schedule(ctx, c)
			Expect(err).ShouldNot(HaveOccurred())
			Expect(got).ShouldNot(BeNil())
			Expect(got.Name).Should(Equal("runner-remote"))
			Expect(got.Namespace).Should(Equal("other-ns"))
			persisted := getRunner(ctx, fx.cli, "runner-remote", "other-ns")
			Expect(persisted.Spec.InUseBy).Should(Equal(
				&maykonfluxcidevv1alpha1.ClaimReference{Name: "claim-cluster", Namespace: "tenant-a"}))
			Expect(persisted.Finalizers).Should(ContainElement("may.konflux-ci.dev/reservation-controller"))
		})
		It("should reserve Runners in namespace then name order across namespaces", func(ctx SpecContext) {
			rNSAZ := newRunner("runner-z", "ns-a", []string{testFlavor})
			rNSBA := newRunner("runner-a", "ns-b", []string{testFlavor})
			rNSAM := newRunner("runner-m", "ns-a", []string{testFlavor})
			fx := newFixture(ctx, "", interceptor.Funcs{}, &rNSAZ, &rNSBA, &rNSAM)
			By("scheduling the first Claim")
			got1, err := fx.sched.Schedule(ctx, newClaim("claim-1", "tenant-a", testFlavor))
			Expect(err).ShouldNot(HaveOccurred())
			Expect(got1).ShouldNot(BeNil())
			Expect(got1.Namespace).Should(Equal("ns-a"))
			Expect(got1.Name).Should(Equal("runner-m"))
			By("scheduling the second Claim")
			got2, err := fx.sched.Schedule(ctx, newClaim("claim-2", "tenant-a", testFlavor))
			Expect(err).ShouldNot(HaveOccurred())
			Expect(got2).ShouldNot(BeNil())
			Expect(got2.Namespace).Should(Equal("ns-a"))
			Expect(got2.Name).Should(Equal("runner-z"))
			By("verifying the Runner in the later namespace stays free")
			expectUnreserved(getRunner(ctx, fx.cli, "runner-a", "ns-b"))
		})
	})

	// Reservations are keyed by Claim namespace and name, so same-named Claims in different namespaces get
	// separate Runners.
	When("two Claims share a name in different namespaces", func() {
		It("should assign independent Runners to each Claim", func(ctx SpecContext) {
			r1 := newRunner("runner-1", testNamespace, []string{testFlavor})
			r2 := newRunner("runner-2", testNamespace, []string{testFlavor})
			fx := newFixture(ctx, testNamespace, interceptor.Funcs{}, &r2, &r1)
			claimA := newClaim("shared-claim", "tenant-a", testFlavor, withClaimPipeline("pipeline-a"))
			claimB := newClaim("shared-claim", "tenant-b", testFlavor, withClaimPipeline("pipeline-b"))
			By("scheduling the Claim in tenant-a")
			gotA, err := fx.sched.Schedule(ctx, claimA)
			Expect(err).ShouldNot(HaveOccurred())
			Expect(gotA).ShouldNot(BeNil())
			Expect(gotA.Name).Should(Equal("runner-1"))
			By("scheduling the same-named Claim in tenant-b")
			gotB, err := fx.sched.Schedule(ctx, claimB)
			Expect(err).ShouldNot(HaveOccurred())
			Expect(gotB).ShouldNot(BeNil())
			Expect(gotB.Name).Should(Equal("runner-2"))
			By("verifying independent persisted reservations")
			checks := []struct {
				runnerName  string
				targetClaim maykonfluxcidevv1alpha1.Claim
				namespace   string
				pipeline    string
			}{
				{runnerName: "runner-1", targetClaim: claimA, namespace: "tenant-a", pipeline: "pipeline-a"},
				{runnerName: "runner-2", targetClaim: claimB, namespace: "tenant-b", pipeline: "pipeline-b"},
			}
			for _, tc := range checks {
				persisted := getRunner(ctx, fx.cli, tc.runnerName, testNamespace)
				Expect(persisted.Spec.InUseBy).Should(Equal(
					&maykonfluxcidevv1alpha1.ClaimReference{Name: "shared-claim", Namespace: tc.namespace}))
				Expect(persisted.Labels).Should(HaveKeyWithValue("tekton.dev/pipeline", tc.pipeline))
				Expect(persisted.Finalizers).Should(ContainElement("may.konflux-ci.dev/reservation-controller"))
				Expect(reservedRunnerNames(ctx, fx.cli, tc.targetClaim)).Should(Equal([]string{tc.runnerName}))
			}
		})
	})

	// The reserved Runner sorts last by name and free matching Runners sort before it. A scheduler that skipped
	// the reserved-Runner lookup would pick a free Runner. The Runner reserved for another Claim sorts first to
	// show that the lookup compares Claim identity. A fully correct reservation (finalizer and pipeline label
	// present) is returned as found; this path never calls Update.
	When("a fully correct reservation already exists for the Claim", func() {
		It("should return the pre-seeded Runner without Update and leave other Runners untouched",
			func(ctx SpecContext) {
				c := newClaim("claim-reserved", "tenant-a", testFlavor, withClaimPipeline("release-pipeline"))
				otherClaim := newClaim("claim-other", "tenant-a", testFlavor)
				otherReserved := newRunner("runner-0-other", testNamespace, []string{testFlavor},
					withRunnerReservedFor(otherClaim))
				free1 := newRunner("runner-a-free", testNamespace, []string{testFlavor})
				free2 := newRunner("runner-b-free", testNamespace, []string{testFlavor})
				reserved := newRunner("runner-z-reserved", testNamespace, []string{testFlavor},
					withRunnerReservedFor(c))
				fx := newFixture(ctx, testNamespace, interceptor.Funcs{}, &otherReserved, &free1, &free2,
					&reserved)
				By("scheduling the Claim")
				got, err := fx.sched.Schedule(ctx, c)
				calls := fx.calls()
				Expect(err).ShouldNot(HaveOccurred())
				Expect(got).ShouldNot(BeNil())
				Expect(calls.Update).Should(BeZero())
				Expect(calls.writes()).Should(BeZero())
				Expect(got.Name).Should(Equal("runner-z-reserved"))
				Expect(got.Namespace).Should(Equal(testNamespace))
				Expect(got.Spec.InUseBy).Should(Equal(
					&maykonfluxcidevv1alpha1.ClaimReference{Name: "claim-reserved", Namespace: "tenant-a"}))
				Expect(got.Finalizers).Should(ContainElement("may.konflux-ci.dev/reservation-controller"))
				Expect(got.Labels).Should(HaveKeyWithValue("tekton.dev/pipeline", "release-pipeline"))
				persisted := getRunner(ctx, fx.cli, "runner-z-reserved", testNamespace)
				Expect(normalizeTypeMeta(*got)).Should(Equal(normalizeTypeMeta(persisted)))
				Expect(reservedRunnerNames(ctx, fx.cli, c)).Should(Equal([]string{"runner-z-reserved"}))
				expectUnreserved(getRunner(ctx, fx.cli, "runner-a-free", testNamespace))
				expectUnreserved(getRunner(ctx, fx.cli, "runner-b-free", testNamespace))
				Expect(getRunner(ctx, fx.cli, "runner-0-other", testNamespace).Spec.InUseBy).Should(Equal(
					&maykonfluxcidevv1alpha1.ClaimReference{Name: "claim-other", Namespace: "tenant-a"}))
			})
	})

	// A Runner with no resource keys cannot match any flavor. Schedule must skip it without panicking and, when
	// nothing else matches, return the flavor error.
	When("free Ready Runners have nil or empty spec.resources", func() {
		It("should skip them without panicking and reserve a matching Runner", func(ctx SpecContext) {
			rNil := newRunner("runner-a", testNamespace, nil)
			Expect(rNil.Spec.Resources).Should(BeNil())
			rEmpty := newRunner("runner-b", testNamespace, []string{})
			Expect(rEmpty.Spec.Resources).ShouldNot(BeNil())
			Expect(rEmpty.Spec.Resources).Should(BeEmpty())
			rMatch := newRunner("runner-c", testNamespace, []string{testFlavor})
			fx := newFixture(ctx, testNamespace, interceptor.Funcs{}, &rNil, &rEmpty, &rMatch)
			c := newClaim("claim-1", "tenant-a", testFlavor, withClaimPipeline("build-pipeline"))
			got, err := fx.sched.Schedule(ctx, c)
			calls := fx.calls()
			Expect(err).ShouldNot(HaveOccurred())
			Expect(got).ShouldNot(BeNil())
			Expect(got.Name).Should(Equal("runner-c"))
			Expect(calls.Update).Should(Equal(1))
			persisted := getRunner(ctx, fx.cli, "runner-c", testNamespace)
			Expect(persisted.Spec.InUseBy).Should(Equal(
				&maykonfluxcidevv1alpha1.ClaimReference{Name: "claim-1", Namespace: "tenant-a"}))
			Expect(persisted.Finalizers).Should(ContainElement("may.konflux-ci.dev/reservation-controller"))
			Expect(persisted.Labels).Should(HaveKeyWithValue("tekton.dev/pipeline", "build-pipeline"))
			expectUnreserved(getRunner(ctx, fx.cli, "runner-a", testNamespace))
			expectUnreserved(getRunner(ctx, fx.cli, "runner-b", testNamespace))
		})
		DescribeTable("should return wrapped ErrNoAvailableRunnerForFlavor when no matching Runner exists",
			func(ctx SpecContext, r maykonfluxcidevv1alpha1.Runner) {
				fx := newFixture(ctx, testNamespace, interceptor.Funcs{}, &r)
				c := newClaim("claim-1", "tenant-a", testFlavor, withClaimPipeline("build-pipeline"))
				got, err := fx.sched.Schedule(ctx, c)
				calls := fx.calls()
				expectFlavorMissError(got, err, calls, "no available runner for flavor arm64")
				expectUnreserved(getRunner(ctx, fx.cli, r.Name, testNamespace))
			},
			Entry("nil spec.resources", newRunner("runner-nil", testNamespace, nil)),
			Entry("empty spec.resources", newRunner("runner-empty", testNamespace, []string{})),
		)
	})
})
