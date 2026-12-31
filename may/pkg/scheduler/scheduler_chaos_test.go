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
	"errors"
	"fmt"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	maykonfluxcidevv1alpha1 "github.com/konflux-ci/may/api/v1alpha1"
)

// expectReservedFor asserts that r is reserved for c, carries claimFinalizer,
// and has tektonPipelineLabel set to pipeline.
func expectReservedFor(
	r maykonfluxcidevv1alpha1.Runner,
	c maykonfluxcidevv1alpha1.Claim,
	pipeline string,
) {
	GinkgoHelper()
	Expect(r.Spec.InUseBy).ShouldNot(BeNil())
	Expect(r.Spec.InUseBy.Name).Should(Equal(c.Name))
	Expect(r.Spec.InUseBy.Namespace).Should(Equal(c.Namespace))
	Expect(r.Finalizers).Should(ContainElement(claimFinalizer))
	Expect(r.Labels).Should(HaveKeyWithValue(tektonPipelineLabel, pipeline))
}

// countCallsByOp returns the number of entries in the call log whose Op equals op.
func countCallsByOp(entries []chaosLogEntry, op chaosOp) int { //nolint:unparam
	n := 0
	for _, e := range entries {
		if e.Op == op {
			n++
		}
	}
	return n
}

var _ = Describe("Schedule under chaos", Label("chaos"), func() {
	When("Update fails with Conflict on the sole free Runner", func() {
		It("should return Conflict naming the Runner, leave it unchanged, and succeed on retry", func(ctx SpecContext) {
			By("seeding a single free Runner and a pending Claim")
			rnr := newRunner("runner-1", testNamespace, []string{testFlavor})
			cl := newClaim("claim-1", "tenant-a", testFlavor, withClaimPipeline("pipe-1"))
			fx := newChaosFixture(ctx, testNamespace, 1, rnr.DeepCopy())
			before := normalizeTypeMeta(getRunner(ctx, fx.live, "runner-1", testNamespace))
			fx.chaos.AddRule(failNth(opUpdate, 1).withError(chaosConflict("runners", "runner-1")))

			By("attempting Schedule expecting Conflict without persisted mutation")
			got, err := fx.sched.Schedule(ctx, cl)
			Expect(got).Should(BeNil())
			Expect(expectConflictDetails(err).Name).Should(Equal("runner-1"))
			expectNotSchedulerSentinel(err)
			Expect(normalizeTypeMeta(getRunner(ctx, fx.live, "runner-1", testNamespace))).Should(Equal(before))

			By("retrying Schedule expecting successful reservation")
			got, err = fx.sched.Schedule(ctx, cl)
			Expect(err).ShouldNot(HaveOccurred())
			Expect(got.Name).Should(Equal("runner-1"))
			expectReservedFor(getRunner(ctx, fx.live, "runner-1", testNamespace), cl, "pipe-1")
		})

		It("should leave the Runner byte-identical across five consecutive Conflicts and succeed on the sixth attempt",
			func(ctx SpecContext) {
				By("seeding a single free Runner and a pending Claim")
				rnr := newRunner("runner-1", testNamespace, []string{testFlavor})
				cl := newClaim("claim-1", "tenant-a", testFlavor, withClaimPipeline("pipe-1"))
				fx := newChaosFixture(ctx, testNamespace, 1, rnr.DeepCopy())
				before := normalizeTypeMeta(getRunner(ctx, fx.live, "runner-1", testNamespace))
				fx.chaos.AddRule(failMatching(opUpdate, func(call chaosCall) bool {
					return call.N <= 5
				}).withError(chaosConflict("runners", "runner-1")))

				By("issuing five conflicting attempts expecting no persisted mutation")
				for i := 1; i <= 5; i++ {
					got, err := fx.sched.Schedule(ctx, cl)
					Expect(got).Should(BeNil())
					Expect(expectConflictDetails(err).Name).Should(Equal("runner-1"))
					expectNotSchedulerSentinel(err)
					Expect(normalizeTypeMeta(getRunner(ctx, fx.live, "runner-1", testNamespace))).Should(Equal(before))
				}

				By("retrying a sixth time expecting successful reservation")
				got, err := fx.sched.Schedule(ctx, cl)
				Expect(err).ShouldNot(HaveOccurred())
				Expect(got.Name).Should(Equal("runner-1"))
				expectReservedFor(getRunner(ctx, fx.live, "runner-1", testNamespace), cl, "pipe-1")
			})
	})

	When("Update persists but the acknowledgement is lost", func() {
		DescribeTable("should return the same Runner on retry with exactly one Runner reserved",
			func(ctx SpecContext, runnerCount int) {
				By("seeding free Runners and a pending Claim")
				// seededNames tracks generated names so assertions stay order-independent.
				seededNames := make([]string, 0, runnerCount)
				objs := make([]client.Object, 0, runnerCount)
				for i := range runnerCount {
					name := fmt.Sprintf("runner-%02d", i)
					seededNames = append(seededNames, name)
					r := newRunner(name, testNamespace, []string{testFlavor})
					objs = append(objs, r.DeepCopy())
				}
				cl := newClaim("claim-1", "tenant-a", testFlavor, withClaimPipeline("pipe-1"))
				fx := newChaosFixture(ctx, testNamespace, 10, objs...)
				// Unconditional on Update #1; "runner" is a neutral label for the timeout error.
				fx.chaos.AddRule(failNth(opUpdate, 1).withError(chaosTimeout(opUpdate, "runner")).lostAck())

				By("attempting Schedule expecting Timeout despite persisted reservation")
				got1, err := fx.sched.Schedule(ctx, cl)
				Expect(got1).Should(BeNil())
				Expect(apierrors.IsTimeout(err)).Should(BeTrue())
				Expect(err.Error()).Should(Equal("Timeout: chaos: Update of runner timed out"))
				expectNotSchedulerSentinel(err)
				// Reservation is persisted regardless of which runner was chosen.
				reserved := reservedRunnerNames(ctx, fx.live, cl)
				Expect(reserved).Should(HaveLen(1))
				chosen := reserved[0]
				Expect(seededNames).Should(ContainElement(chosen))
				expectReservedFor(getRunner(ctx, fx.live, chosen, testNamespace), cl, "pipe-1")

				By("retrying Schedule expecting idempotent return without second write")
				got2, err := fx.sched.Schedule(ctx, cl)
				Expect(err).ShouldNot(HaveOccurred())
				Expect(got2).ShouldNot(BeNil())
				Expect(got2.Name).Should(Equal(chosen))
				Expect(reservedRunnerNames(ctx, fx.live, cl)).Should(Equal([]string{chosen}))
				expectReservedFor(getRunner(ctx, fx.live, chosen, testNamespace), cl, "pipe-1")
				Expect(countCallsByOp(fx.chaos.Calls(), opUpdate)).Should(Equal(1))
			},
			Entry("1 free Runner", 1),
			Entry("3 free Runners", 3),
			Entry("10 free Runners", 10),
		)
	})

	When("List calls fail", func() {
		DescribeTable("should return error with no write and succeed on retry",
			func(ctx SpecContext, callNum int, wantMsg string) {
				By("seeding a single free Runner and a pending Claim")
				rnr := newRunner("runner-1", testNamespace, []string{testFlavor})
				cl := newClaim("claim-1", "tenant-a", testFlavor, withClaimPipeline("pipe-1"))
				fx := newChaosFixture(ctx, testNamespace, 3, rnr.DeepCopy())
				fx.chaos.AddRule(failNth(opList, callNum))

				By("attempting Schedule expecting List failure without write")
				got, err := fx.sched.Schedule(ctx, cl)
				Expect(got).Should(BeNil())
				Expect(err).Should(MatchError(wantMsg))
				expectNotSchedulerSentinel(err)
				Expect(countCallsByOp(fx.chaos.Calls(), opUpdate)).Should(BeZero())
				expectUnreserved(getRunner(ctx, fx.live, "runner-1", testNamespace))

				By("retrying Schedule expecting successful reservation")
				got, err = fx.sched.Schedule(ctx, cl)
				Expect(err).ShouldNot(HaveOccurred())
				Expect(got.Name).Should(Equal("runner-1"))
				expectReservedFor(getRunner(ctx, fx.live, "runner-1", testNamespace), cl, "pipe-1")
			},
			Entry("first List (findAlreadyReserved)", 1, "chaos: injected List failure #1 for RunnerList"),
			Entry("second List (listFreeRunners)", 2, "chaos: injected List failure #2 for RunnerList"),
		)

		It(
			"should keep persisted Runner either fully unreserved or fully reserved across 200 attempts with 50% List failures",
			func(ctx SpecContext) {
				By("seeding a single free Runner and a pending Claim")
				rnr := newRunner("runner-1", testNamespace, []string{testFlavor})
				cl := newClaim("claim-1", "tenant-a", testFlavor, withClaimPipeline("pipe-1"))
				fx := newChaosFixture(ctx, testNamespace, 42, rnr.DeepCopy())
				fx.chaos.AddRule(failWithProbability(opList, 0.5))

				By("running 200 Schedule attempts under probabilistic List failures")
				successes := 0
				failures := 0
				for range 200 {
					got, err := fx.sched.Schedule(ctx, cl)
					if err == nil {
						successes++
						Expect(got.Name).Should(Equal("runner-1"))
					} else {
						failures++
						Expect(got).Should(BeNil())
						expectNotSchedulerSentinel(err)
						Expect(err).Should(MatchError(ContainSubstring("chaos: injected List failure")))
					}
					persisted := getRunner(ctx, fx.live, "runner-1", testNamespace)
					if persisted.Spec.InUseBy == nil {
						expectUnreserved(persisted)
					} else {
						expectReservedFor(persisted, cl, "pipe-1")
					}
				}
				Expect(successes).Should(BeNumerically(">=", 1))
				Expect(failures).Should(BeNumerically(">=", 1))
			})
	})

	When("the context is canceled", func() {
		It("should return context.Canceled with zero writes when already canceled before Schedule", func(ctx SpecContext) {
			By("seeding a single free Runner and a pending Claim")
			rnr := newRunner("runner-1", testNamespace, []string{testFlavor})
			cl := newClaim("claim-1", "tenant-a", testFlavor)
			fx := newChaosFixture(ctx, testNamespace, 5, rnr.DeepCopy())
			before := normalizeTypeMeta(getRunner(ctx, fx.live, "runner-1", testNamespace))
			cancelCtx, cancel := context.WithCancel(ctx)
			cancel()

			By("attempting Schedule with canceled context expecting no writes")
			got, err := fx.sched.Schedule(cancelCtx, cl)
			Expect(got).Should(BeNil())
			Expect(errors.Is(err, context.Canceled)).Should(BeTrue())
			expectNotSchedulerSentinel(err)
			Expect(countCallsByOp(fx.chaos.Calls(), opUpdate)).Should(BeZero())
			Expect(normalizeTypeMeta(getRunner(ctx, fx.live, "runner-1", testNamespace))).Should(Equal(before))
		})

		DescribeTable(
			"should return context.Canceled with nothing persisted when canceled before Update, "+
				"then succeed with a fresh context",
			func(ctx SpecContext, seed int64, hookFn func(context.CancelFunc) chaosHook) {
				By("seeding a single free Runner and a pending Claim")
				rnr := newRunner("runner-1", testNamespace, []string{testFlavor})
				cl := newClaim("claim-1", "tenant-a", testFlavor, withClaimPipeline("pipe-1"))
				fx := newChaosFixture(ctx, testNamespace, seed, rnr.DeepCopy())
				before := normalizeTypeMeta(getRunner(ctx, fx.live, "runner-1", testNamespace))
				cancelCtx, cancel := context.WithCancel(ctx)
				defer cancel()
				fx.chaos.AddHook(hookFn(cancel))

				By("attempting Schedule expecting cancellation before Update")
				got, err := fx.sched.Schedule(cancelCtx, cl)
				Expect(got).Should(BeNil())
				Expect(errors.Is(err, context.Canceled)).Should(BeTrue())
				expectNotSchedulerSentinel(err)
				Expect(normalizeTypeMeta(getRunner(ctx, fx.live, "runner-1", testNamespace))).Should(Equal(before))

				By("retrying with fresh context expecting successful reservation")
				got, err = fx.sched.Schedule(ctx, cl)
				Expect(err).ShouldNot(HaveOccurred())
				Expect(got.Name).Should(Equal("runner-1"))
				expectReservedFor(getRunner(ctx, fx.live, "runner-1", testNamespace), cl, "pipe-1")
			},
			Entry("after the free List", int64(6), func(cancel context.CancelFunc) chaosHook {
				return afterNth(opList, 2, func(chaosCall) { cancel() })
			}),
			Entry("in the Update before-hook", int64(7), func(cancel context.CancelFunc) chaosHook {
				return beforeNth(opUpdate, 1, func(chaosCall) { cancel() })
			}),
		)
	})

	When("the chosen Runner mutates between List and Update", func() {
		It("should return NotFound naming the Runner when deleted before Update, "+
			"recreate nothing, and reserve another on retry", func(ctx SpecContext) {
			By("seeding two free Runners and a pending Claim")
			r1 := newRunner("runner-1", testNamespace, []string{testFlavor})
			r2 := newRunner("runner-2", testNamespace, []string{testFlavor})
			cl := newClaim("claim-1", "tenant-a", testFlavor, withClaimPipeline("pipe-1"))
			fx := newChaosFixture(ctx, testNamespace, 100, r1.DeepCopy(), r2.DeepCopy())
			var deletedKey client.ObjectKey
			fx.chaos.AddHook(beforeNth(opUpdate, 1, func(call chaosCall) {
				By("deleting the chosen Runner before Update")
				deletedKey = call.Key
				target := maykonfluxcidevv1alpha1.Runner{}
				Expect(fx.live.Get(ctx, call.Key, &target)).Should(Succeed())
				Expect(fx.live.Delete(ctx, &target)).Should(Succeed())
			}))

			By("attempting Schedule expecting NotFound without recreation")
			got, err := fx.sched.Schedule(ctx, cl)
			Expect(got).Should(BeNil())
			Expect(apierrors.IsNotFound(err)).Should(BeTrue())
			var statusErr apierrors.APIStatus
			Expect(errors.As(err, &statusErr)).Should(BeTrue())
			details := statusErr.Status().Details
			Expect(details).ShouldNot(BeNil())
			Expect([]string{"runner-1", "runner-2"}).Should(ContainElement(deletedKey.Name))
			Expect(deletedKey.Namespace).Should(Equal(testNamespace))
			Expect(details.Name).Should(Equal(deletedKey.Name))
			expectNotSchedulerSentinel(err)
			Expect(apierrors.IsNotFound(fx.live.Get(ctx, deletedKey,
				&maykonfluxcidevv1alpha1.Runner{}))).Should(BeTrue())

			By("retrying Schedule expecting reservation of the other Runner")
			got, err = fx.sched.Schedule(ctx, cl)
			Expect(err).ShouldNot(HaveOccurred())
			Expect(got).ShouldNot(BeNil())
			// Derive remaining name from deletedKey; order-independent.
			remainingName := "runner-1"
			if deletedKey.Name == "runner-1" {
				remainingName = "runner-2"
			}
			Expect(got.Name).Should(Equal(remainingName))
			expectReservedFor(
				getRunner(ctx, fx.live, remainingName, testNamespace), cl, "pipe-1",
			)
		})

		It("should return Conflict when the Runner flips to Cleaning before Update "+
			"and refuse to reserve the Cleaning Runner on retry", func(ctx SpecContext) {
			By("seeding one free Runner and a pending Claim")
			r1 := newRunner("runner-1", testNamespace, []string{testFlavor})
			cl := newClaim("claim-1", "tenant-a", testFlavor, withClaimPipeline("pipe-1"))
			fx := newChaosFixture(ctx, testNamespace, 101, r1.DeepCopy())
			fx.chaos.AddHook(beforeNth(opUpdate, 1, func(call chaosCall) {
				By("flipping the chosen Runner to Cleaning before Update")
				Expect(flipRunnerReady(ctx, fx.live, call.Key.Name)).Should(Succeed())
			}))

			By("attempting Schedule expecting Conflict without reservation")
			got, err := fx.sched.Schedule(ctx, cl)
			Expect(got).Should(BeNil())
			Expect(expectConflictDetails(err).Name).Should(Equal("runner-1"))
			expectNotSchedulerSentinel(err)
			expectUnreserved(getRunner(ctx, fx.live, "runner-1", testNamespace))

			By("retrying Schedule expecting no available Runner")
			got, err = fx.sched.Schedule(ctx, cl)
			Expect(got).Should(BeNil())
			expectUnwrappedSentinel(err, ErrNoAvailableRunner, "no available runner")
			Expect(reservedRunnerNames(ctx, fx.live, cl)).Should(BeEmpty())
		})

		It("should return Conflict when a neighbor adds labels before Update "+
			"and preserve both the neighbor's label and reservation on retry", func(ctx SpecContext) {
			By("seeding one free Runner and a pending Claim")
			r1 := newRunner("runner-1", testNamespace, []string{testFlavor})
			cl := newClaim("claim-1", "tenant-a", testFlavor, withClaimPipeline("pipe-1"))
			fx := newChaosFixture(ctx, testNamespace, 102, r1.DeepCopy())
			fx.chaos.AddHook(beforeNth(opUpdate, 1, func(call chaosCall) {
				By("adding a neighbor label before Update to force Conflict")
				target := maykonfluxcidevv1alpha1.Runner{}
				Expect(fx.live.Get(ctx, call.Key, &target)).Should(Succeed())
				if target.Labels == nil {
					target.Labels = map[string]string{}
				}
				target.Labels["neighbor/tag"] = "keep"
				Expect(fx.live.Update(ctx, &target)).Should(Succeed())
			}))

			By("attempting Schedule expecting Conflict preserving neighbor label")
			got, err := fx.sched.Schedule(ctx, cl)
			Expect(got).Should(BeNil())
			Expect(expectConflictDetails(err).Name).Should(Equal("runner-1"))
			expectNotSchedulerSentinel(err)
			persisted := getRunner(ctx, fx.live, "runner-1", testNamespace)
			expectUnreserved(persisted)
			Expect(persisted.Labels).Should(HaveKeyWithValue("neighbor/tag", "keep"))

			By("retrying Schedule expecting reservation preserving neighbor label")
			got, err = fx.sched.Schedule(ctx, cl)
			Expect(err).ShouldNot(HaveOccurred())
			Expect(got.Name).Should(Equal("runner-1"))
			stored := getRunner(ctx, fx.live, "runner-1", testNamespace)
			Expect(stored.Labels).Should(HaveKeyWithValue("neighbor/tag", "keep"))
			expectReservedFor(stored, cl, "pipe-1")
		})
	})

	When("Claim B reserves Claim A's chosen Runner between List and Update via hook", func() {
		It("should return Conflict to Claim A, keep Claim B's reservation intact, "+
			"and return ErrNoAvailableRunner on Claim A's retry when one Runner exists", func(ctx SpecContext) {
			By("seeding one Runner and two Claims with distinct pipelines")
			r1 := newRunner("runner-1", testNamespace, []string{testFlavor})
			claimA := newClaim("claim-a", "tenant-a", testFlavor, withClaimPipeline("pipe-a"))
			claimB := newClaim("claim-b", "tenant-a", testFlavor, withClaimPipeline("pipe-b"))
			replicas := newChaosReplicas(ctx, testNamespace, 2, 200, r1.DeepCopy())
			var bRes *maykonfluxcidevv1alpha1.Runner
			var bErr error
			replicas[0].chaos.AddHook(beforeNth(opUpdate, 1, func(chaosCall) {
				By("reserving the chosen Runner for Claim B before Claim A Updates")
				bRes, bErr = replicas[1].sched.Schedule(ctx, claimB)
			}))

			By("attempting Claim A Schedule expecting Conflict while B holds reservation")
			got, err := replicas[0].sched.Schedule(ctx, claimA)
			Expect(bErr).ShouldNot(HaveOccurred())
			Expect(bRes.Name).Should(Equal("runner-1"))
			Expect(got).Should(BeNil())
			Expect(expectConflictDetails(err).Name).Should(Equal("runner-1"))
			expectReservedFor(
				getRunner(ctx, replicas[0].live, "runner-1", testNamespace), claimB, "pipe-b",
			)

			By("retrying Claim A expecting no available Runner while B keeps reservation")
			got, err = replicas[0].sched.Schedule(ctx, claimA)
			Expect(got).Should(BeNil())
			expectUnwrappedSentinel(err, ErrNoAvailableRunner, "no available runner")
			expectReservedFor(
				getRunner(ctx, replicas[0].live, "runner-1", testNamespace), claimB, "pipe-b",
			)
		})

		It("should keep Claim B's reservation intact and assign the other Runner to Claim A "+
			"when two Runners exist", func(ctx SpecContext) {
			By("seeding two Runners and two Claims with distinct pipelines")
			r1 := newRunner("runner-1", testNamespace, []string{testFlavor})
			r2 := newRunner("runner-2", testNamespace, []string{testFlavor})
			claimA := newClaim("claim-a", "tenant-a", testFlavor, withClaimPipeline("pipe-a"))
			claimB := newClaim("claim-b", "tenant-a", testFlavor, withClaimPipeline("pipe-b"))
			replicas := newChaosReplicas(ctx, testNamespace, 2, 201, r1.DeepCopy(), r2.DeepCopy())
			var bRes *maykonfluxcidevv1alpha1.Runner
			var bErr error
			replicas[0].chaos.AddHook(beforeNth(opUpdate, 1, func(chaosCall) {
				By("reserving one Runner for Claim B before Claim A Updates")
				bRes, bErr = replicas[1].sched.Schedule(ctx, claimB)
			}))

			By("attempting Claim A Schedule handling possible Conflict then verifying distinct assignment")
			gotA, errA := replicas[0].sched.Schedule(ctx, claimA)
			if errA != nil {
				Expect(apierrors.IsConflict(errA)).Should(BeTrue())
				gotA, errA = replicas[0].sched.Schedule(ctx, claimA)
			}
			Expect(bErr).ShouldNot(HaveOccurred())
			Expect(bRes).ShouldNot(BeNil())
			Expect(errA).ShouldNot(HaveOccurred())
			Expect(gotA).ShouldNot(BeNil())
			Expect(gotA.Name).ShouldNot(Equal(bRes.Name))
			Expect([]string{gotA.Name, bRes.Name}).Should(ConsistOf("runner-1", "runner-2"))
			expectReservedFor(
				getRunner(ctx, replicas[0].live, gotA.Name, testNamespace), claimA, "pipe-a",
			)
			expectReservedFor(
				getRunner(ctx, replicas[0].live, bRes.Name, testNamespace), claimB, "pipe-b",
			)
		})
	})

	When("the Runner pool drains and refills", func() {
		It("should reserve all K Runners, return ErrNoAvailableRunner for the (K+1)-th Claim, "+
			"and schedule it after a new Ready Runner appears", func(ctx SpecContext) {
			By("seeding three Runners and four pending Claims")
			r1 := newRunner("runner-1", testNamespace, []string{testFlavor})
			r2 := newRunner("runner-2", testNamespace, []string{testFlavor})
			r3 := newRunner("runner-3", testNamespace, []string{testFlavor})
			fx := newChaosFixture(ctx, testNamespace, 300, r1.DeepCopy(), r2.DeepCopy(), r3.DeepCopy())
			c1 := newClaim("claim-1", "tenant-a", testFlavor, withClaimPipeline("pipe-1"))
			c2 := newClaim("claim-2", "tenant-a", testFlavor, withClaimPipeline("pipe-2"))
			c3 := newClaim("claim-3", "tenant-a", testFlavor, withClaimPipeline("pipe-3"))
			c4 := newClaim("claim-4", "tenant-a", testFlavor, withClaimPipeline("pipe-4"))
			claims := []maykonfluxcidevv1alpha1.Claim{c1, c2, c3}
			assigned := make([]string, 0, 3)

			By("scheduling the first K Claims expecting distinct reservations")
			for _, cl := range claims {
				got, err := fx.sched.Schedule(ctx, cl)
				Expect(err).ShouldNot(HaveOccurred())
				assigned = append(assigned, got.Name)
			}
			Expect(assigned).Should(ConsistOf("runner-1", "runner-2", "runner-3"))

			By("attempting the (K+1)-th Claim expecting no available Runner")
			got, err := fx.sched.Schedule(ctx, c4)
			Expect(got).Should(BeNil())
			expectUnwrappedSentinel(err, ErrNoAvailableRunner, "no available runner")
			Expect(countCallsByOp(fx.chaos.Calls(), opUpdate)).Should(Equal(3))

			By("creating a new Ready Runner and retrying the pending Claim")
			r4 := newRunner("runner-4", testNamespace, []string{testFlavor})
			Expect(fx.live.Create(ctx, r4.DeepCopy())).Should(Succeed())
			got, err = fx.sched.Schedule(ctx, c4)
			Expect(err).ShouldNot(HaveOccurred())
			Expect(got.Name).Should(Equal("runner-4"))
			expectReservedFor(
				getRunner(ctx, fx.live, "runner-4", testNamespace), c4, "pipe-4",
			)

			By("verifying the first K Claims kept their original Runners")
			for i, name := range assigned {
				expectReservedFor(
					getRunner(ctx, fx.live, name, testNamespace),
					claims[i],
					fmt.Sprintf("pipe-%d", i+1),
				)
			}
		})
	})

	When("a Runner in another namespace is already reserved for the Claim "+
		"alongside a free local Runner", func() {
		It("should reserve the local free Runner and leave the foreign-namespace decoy byte-identical",
			func(ctx SpecContext) {
				By("seeding a foreign-namespace decoy and a local free Runner")
				cl := newClaim("claim-decoy", testNamespace, testFlavor, withClaimPipeline("pipe-decoy"))
				decoy := newRunner(
					"runner-decoy", propNamespaceOther, []string{testFlavor}, withRunnerReservedFor(cl),
				)
				free := newRunner("runner-free", testNamespace, []string{testFlavor})
				fx := newChaosFixture(ctx, testNamespace, 400, decoy.DeepCopy(), free.DeepCopy())
				decoyBefore := normalizeTypeMeta(getRunner(ctx, fx.live, "runner-decoy", propNamespaceOther))

				By("scheduling the Claim expecting the local Runner and intact decoy")
				got, err := fx.sched.Schedule(ctx, cl)
				Expect(err).ShouldNot(HaveOccurred())
				Expect(got).ShouldNot(BeNil())
				Expect(got.Name).Should(Equal("runner-free"))
				Expect(got.Namespace).Should(Equal(testNamespace))
				expectReservedFor(
					getRunner(ctx, fx.live, "runner-free", testNamespace), cl, "pipe-decoy",
				)
				Expect(normalizeTypeMeta(
					getRunner(ctx, fx.live, "runner-decoy", propNamespaceOther),
				)).Should(Equal(decoyBefore))
			})
	})
})
