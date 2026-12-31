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
	"hash/fnv"
	"testing"

	maykonfluxcidevv1alpha1 "github.com/konflux-ci/may/api/v1alpha1"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// seedFromBytes hashes data with FNV-1a into a non-negative int64 seed for
// deterministic list shuffling during fuzz runs.
func seedFromBytes(data []byte) int64 {
	h := fnv.New64a()
	_, _ = h.Write(data)
	return int64(h.Sum64() & 0x7fffffffffffffff)
}

// snapshotRunnersByKey lists all Runners from cli and returns them indexed by
// ObjectKey with normalized TypeMeta for equality comparisons.
func snapshotRunnersByKey(
	ctx context.Context,
	cli client.Client,
	desc string,
) map[client.ObjectKey]maykonfluxcidevv1alpha1.Runner {
	rl := maykonfluxcidevv1alpha1.RunnerList{}
	Expect(cli.List(ctx, &rl)).ShouldNot(HaveOccurred(), desc)
	out := make(map[client.ObjectKey]maykonfluxcidevv1alpha1.Runner, len(rl.Items))
	for i := range rl.Items {
		item := rl.Items[i]
		out[client.ObjectKeyFromObject(&item)] = normalizeTypeMeta(item)
	}
	return out
}

// expectRunnersUnchanged asserts that every Runner in cli matches its before
// snapshot, excluding the single ObjectKey skip (if non-zero).
func expectRunnersUnchanged(
	ctx context.Context,
	cli client.Client,
	before map[client.ObjectKey]maykonfluxcidevv1alpha1.Runner,
	skip client.ObjectKey,
	desc string,
) {
	after := snapshotRunnersByKey(ctx, cli, desc)
	Expect(after).Should(HaveLen(len(before)), desc)
	for key, want := range before {
		if key == skip {
			continue
		}
		Expect(after[key]).Should(Equal(want), desc)
	}
}

// expectNoScheduleWrite asserts that Schedule returned nil, issued zero Update
// calls, and left every Runner in fx.live unchanged.
func expectNoScheduleWrite(
	ctx context.Context,
	fx *chaosFixture,
	got *maykonfluxcidevv1alpha1.Runner,
	beforeByKey map[client.ObjectKey]maykonfluxcidevv1alpha1.Runner,
	desc string,
) {
	GinkgoHelper()
	Expect(got).Should(BeNil(), desc)
	Expect(countCallsByOp(fx.chaos.Calls(), opUpdate)).Should(BeZero(), desc)
	expectRunnersUnchanged(ctx, fx.live, beforeByKey, client.ObjectKey{}, desc)
}

// verifyOracleScenario runs Schedule against cluster under shuffled list order
// and checks that the outcome, error identity, and persisted Runner state match
// the independent eligibility oracle.
func verifyOracleScenario(ctx context.Context, cluster propCluster, seed int64, desc string) {
	objs := make([]client.Object, len(cluster.Runners))
	for i := range cluster.Runners {
		objs[i] = cluster.Runners[i].DeepCopy()
	}
	fx := newChaosFixture(ctx, testNamespace, seed, objs...)
	fx.chaos.SetListOrder(orderShuffled)
	beforeByKey := snapshotRunnersByKey(ctx, fx.live, desc)
	got, err := fx.sched.Schedule(ctx, cluster.Claim)
	if !rawClaimPending(cluster.Claim) {
		expectNoScheduleWrite(ctx, fx, got, beforeByKey, desc)
		Expect(err).Should(BeIdenticalTo(ErrClaimNotSchedulable), desc)
		Expect(err).Should(MatchError("claim not schedulable"), desc)
		return
	}
	if len(freeReadyRunners(cluster.Runners, testNamespace)) == 0 {
		expectNoScheduleWrite(ctx, fx, got, beforeByKey, desc)
		Expect(err).Should(BeIdenticalTo(ErrNoAvailableRunner), desc)
		Expect(err).Should(MatchError("no available runner"), desc)
		return
	}
	eligible := eligibleRunnerNames(cluster.Runners, cluster.Claim, testNamespace)
	if len(eligible) == 0 {
		expectNoScheduleWrite(ctx, fx, got, beforeByKey, desc)
		Expect(IsNoAvailableRunnerForFlavor(err)).Should(BeTrue(), desc)
		Expect(err).Should(MatchError(
			"no available runner for flavor "+cluster.Claim.Spec.Flavor), desc)
		return
	}
	Expect(err).ShouldNot(HaveOccurred(), desc)
	Expect(got).ShouldNot(BeNil(), desc)
	Expect(got.Namespace).Should(Equal(testNamespace), desc)
	Expect(eligible).Should(ContainElement(got.Name), desc)
	stored := getRunner(ctx, fx.live, got.Name, testNamespace)
	Expect(stored.Spec.InUseBy).Should(Equal(
		&maykonfluxcidevv1alpha1.ClaimReference{
			Name:      cluster.Claim.Name,
			Namespace: cluster.Claim.Namespace,
		}), desc)
	Expect(stored.Finalizers).Should(ContainElement(claimFinalizer), desc)
	expectRunnersUnchanged(ctx, fx.live, beforeByKey, client.ObjectKey{
		Name:      got.Name,
		Namespace: testNamespace,
	}, desc)
}

var _ = Describe("Schedule property invariants", Label("property"), func() {
	When("evaluated against an independent oracle over seeds 1 to 200", func() {
		It("should match eligibility, error identity, and single-Runner persistence on every seed",
			func(ctx SpecContext) {
				for seed := int64(1); seed <= 200; seed++ {
					verifyOracleScenario(ctx, generateCluster(seed), seed, fmt.Sprintf("seed=%d", seed))
				}
			})
	})
	When("driven through 50 seeds of 300 stateful model steps", func() {
		It("should match the model's outcomes and reservations after every step", func(ctx SpecContext) {
			for seed := int64(1); seed <= 50; seed++ {
				st := newModelState()
				ch := seedChooser{source: newSeededRand(seed, modelStream)}
				fx := newChaosFixture(ctx, testNamespace, seed)
				fx.chaos.SetListOrder(orderShuffled)
				history := make([]modelOp, 0, 300)
				for step := 0; step < 300; step++ {
					op := nextModelOp(ch, st)
					history = append(history, op)
					exp := expectFromModel(st, op)
					out, harnessErr := applyToCluster(ctx, fx, st, op)
					msg := func() string {
						return fmt.Sprintf("seed=%d step=%d\n%s", seed, step, formatOpHistory(history))
					}
					Expect(harnessErr).ShouldNot(HaveOccurred(), msg)
					switch exp.ErrClass {
					case errNotSchedulable:
						Expect(out.RunnerName).Should(BeEmpty(), msg)
						Expect(out.Err).Should(BeIdenticalTo(ErrClaimNotSchedulable), msg)
						Expect(out.Err).Should(MatchError("claim not schedulable"), msg)
					case errNoRunner:
						Expect(out.RunnerName).Should(BeEmpty(), msg)
						Expect(out.Err).Should(BeIdenticalTo(ErrNoAvailableRunner), msg)
						Expect(out.Err).Should(MatchError("no available runner"), msg)
					case errNoFlavor:
						Expect(out.RunnerName).Should(BeEmpty(), msg)
						Expect(IsNoAvailableRunnerForFlavor(out.Err)).Should(BeTrue(), msg)
						Expect(out.Err).Should(MatchError(
							"no available runner for flavor "+st.Claims[op.ClaimName].Spec.Flavor), msg)
					case errNone:
						Expect(out.Err).ShouldNot(HaveOccurred(), msg)
						if op.Kind == opScheduleClaim {
							Expect(exp.Eligible).Should(ContainElement(out.RunnerName), msg)
						} else {
							Expect(out.RunnerName).Should(BeEmpty(), msg)
						}
					}
					applyToModel(st, op, out)
					res, resErr := reservationsByClaim(ctx, fx.live)
					Expect(resErr).ShouldNot(HaveOccurred(), msg)
					Expect(res).Should(Equal(st.modelReservations()), msg)
					defects, integrityErr := checkReservationIntegrity(ctx, fx.live, nil)
					Expect(integrityErr).ShouldNot(HaveOccurred(), msg)
					Expect(defects).Should(BeEmpty(), msg)
				}
			}
		})
	})
})

// FuzzSchedule fuzzes Schedule by decoding arbitrary byte slices into
// propCluster scenarios and checking them against verifyOracleScenario.
// Give the fuzzer enough narishkeit and it will eventually find the corner case
// nobody thought to write by hand.
func FuzzSchedule(f *testing.F) {
	seeds := [][]byte{
		{},
		{0},
		{3, 0, 1, 1, 0, 1, 1, 1, 1},
		{0, 2, 2, 1, 0, 1, 0, 0, 0},
		{0, 3, 2, 1, 0, 1, 0, 0, 0},
		{0, 4, 2, 1, 0, 1, 0, 0, 0},
		{0, 0, 4, 0, 0, 0, 0, 1, 0, 1, 0, 0, 0, 1, 1, 1},
		{1, 1, 11, 1, 0, 1, 0, 1, 0, 1, 0, 1, 1, 0, 0, 1, 1, 0},
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		RegisterTestingT(t)
		verifyOracleScenario(t.Context(), decodeCluster(data), seedFromBytes(data), fmt.Sprintf("fuzz=%x", data))
	})
}

// BenchmarkSchedule benchmarks Schedule across 10, 100, and 1000 Runners for
// both free and mostly-reserved cluster shapes.
func BenchmarkSchedule(b *testing.B) {
	RegisterTestingT(b)
	for _, size := range []int{10, 100, 1000} {
		b.Run(fmt.Sprintf("free/%d", size), func(b *testing.B) { benchmarkShape(b, size, false) })
		b.Run(fmt.Sprintf("reserved/%d", size), func(b *testing.B) { benchmarkShape(b, size, true) })
	}
}

// benchmarkShape runs a single Schedule benchmark sub-case with size Runners,
// pausing the timer during per-iteration fake client setup.
func benchmarkShape(b *testing.B, size int, reserved bool) {
	RegisterTestingT(b)
	b.ReportAllocs()
	ctx := b.Context()
	c := newClaim("bench-claim", testNamespace, testFlavor)
	for b.Loop() {
		b.StopTimer()
		cli := newFakeClient(ctx, benchmarkRunners(size, reserved, c)...)
		sched := New(cli, cli.Scheme(), testNamespace)
		b.StartTimer()
		_, _ = sched.Schedule(ctx, c)
	}
}

// benchmarkRunners constructs size Runner objects for BenchmarkSchedule; when
// reserved is true, the first size-1 Runners are held by other Claims and the
// last is already reserved for c.
func benchmarkRunners(size int, reserved bool, c maykonfluxcidevv1alpha1.Claim) []client.Object {
	objs := make([]client.Object, 0, size)
	for i := range size {
		opts := []func(*maykonfluxcidevv1alpha1.Runner){}
		if reserved && i < size-1 {
			opts = append(
				opts,
				withRunnerReservedFor(
					newClaim(fmt.Sprintf("other-%04d", i), testNamespace, testFlavor),
				),
			)
		}
		if reserved && i == size-1 {
			opts = append(opts, withRunnerReservedFor(c))
		}
		r := newRunner(fmt.Sprintf("runner-%04d", i), testNamespace, []string{testFlavor}, opts...)
		objs = append(objs, &r)
	}
	return objs
}
