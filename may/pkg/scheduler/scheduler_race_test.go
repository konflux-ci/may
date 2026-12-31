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
	"sync"
	"sync/atomic"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/gleak"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	maykonfluxcidevv1alpha1 "github.com/konflux-ci/may/api/v1alpha1"
)

const (
	// raceGoroutines is the default concurrency level for contention race specs.
	raceGoroutines = 64
	// raceSoakWorkers is the number of concurrent worker goroutines in the soak spec.
	raceSoakWorkers = 16
	// raceSoakClaimsPerWorker is the number of distinct Claims scheduled by each soak worker.
	raceSoakClaimsPerWorker = 25
	// raceSameClaimWorkers is the number of goroutines concurrently scheduling the same Claim.
	raceSameClaimWorkers = 32
	// raceSpecTimeout bounds the wall-clock duration of each concurrent race spec.
	raceSpecTimeout = 90 * time.Second
	// raceNeighborIterations caps each neighbor goroutine's loop to bound
	// the memory and runtime of unit specs. The one exception is the deleters
	// of the deleters-and-adders spec, which run past the cap until their first
	// deletion.
	raceNeighborIterations = 20
)

var _ = Describe("Schedule under concurrency", Label("race"), func() {
	When("16 workers schedule 25 distinct Claims each through one shared Scheduler", func() {
		It("should reserve at most one Runner per Claim with intact reservations and only allowed errors",
			MustPassRepeatedly(5), SpecTimeout(raceSpecTimeout), func(ctx SpecContext) {
				By("seeding 200 free Runners and 400 distinct Claims")
				runnerObjs := newRaceRunners("runner-%03d", 200)
				fx := newChaosFixture(ctx, testNamespace, 11, runnerObjs...)
				DeferCleanup(func() { dumpCallLogsOnFailure([]*chaosFixture{fx}) })
				fx.chaos.SetListOrder(orderShuffled)

				totalClaims := raceSoakWorkers * raceSoakClaimsPerWorker
				claimsList := make([]maykonfluxcidevv1alpha1.Claim, totalClaims)
				pipelineOf := map[string]string{}
				for idx := range totalClaims {
					name := fmt.Sprintf("claim-w%d-c%d", idx/raceSoakClaimsPerWorker, idx%raceSoakClaimsPerWorker)
					cl := newClaim(name, testNamespace, testFlavor, withClaimPipeline("pipe-"+name))
					claimsList[idx] = cl
					pipelineOf[claimKey(cl)] = "pipe-" + name
				}

				results := make([]raceResult, totalClaims)
				var wg sync.WaitGroup
				start := make(chan struct{})
				By("running 16 concurrent workers scheduling 25 Claims each")
				for widx := range raceSoakWorkers {
					wg.Add(1)
					go func(workerIdx int) {
						defer wg.Done()
						defer GinkgoRecover()
						if !waitStartBarrier(ctx, start) {
							return
						}
						for cidx := range raceSoakClaimsPerWorker {
							if ctx.Err() != nil {
								return
							}
							globalIdx := workerIdx*raceSoakClaimsPerWorker + cidx
							cl := claimsList[globalIdx]
							res, err := fx.sched.Schedule(ctx, cl)
							results[globalIdx] = newRaceResult(res, err, claimKey(cl))
						}
					}(widx)
				}
				close(start)
				wg.Wait()
				By("verifying allowed outcomes and reservation invariants after quiescence")

				successes := map[string]string{}
				for _, res := range results {
					if res.err != nil {
						Expect(isAllowedRaceOutcome(res.err)).Should(BeTrue(),
							fmt.Sprintf("unexpected error for %s: %v", res.claimKey, res.err))
					} else {
						successes[res.claimKey] = res.runnerName
					}
				}
				// Non-vacuous success floor: at least one Claim must have been scheduled.
				Expect(successes).ShouldNot(
					BeEmpty(),
					"no Claim was scheduled; the invariants held vacuously",
				)
				assertRaceInvariants(ctx, fx.live, successes, pipelineOf, 0)
			})
	})

	When("32 goroutines schedule the same Claim against one free Runner", func() {
		It("should reserve that sole Runner once and return only that Runner, Conflict, or ErrNoAvailableRunner",
			MustPassRepeatedly(5), SpecTimeout(raceSpecTimeout), func(ctx SpecContext) {
				By("seeding one free Runner and one shared pending Claim")
				r1 := newRunner("runner-1", testNamespace, []string{testFlavor})
				fx := newChaosFixture(ctx, testNamespace, 12, &r1)
				DeferCleanup(func() { dumpCallLogsOnFailure([]*chaosFixture{fx}) })
				sharedClaim := newClaim("claim-shared", "tenant-a", testFlavor, withClaimPipeline("pipe-shared"))
				pipelineOf := map[string]string{claimKey(sharedClaim): "pipe-shared"}

				results := make([]raceResult, raceSameClaimWorkers)
				var wg sync.WaitGroup
				start := make(chan struct{})
				By("running 32 concurrent Schedule calls for the same Claim")
				for idx := range raceSameClaimWorkers {
					wg.Add(1)
					go func(slot int) {
						defer wg.Done()
						defer GinkgoRecover()
						if !waitStartBarrier(ctx, start) {
							return
						}
						res, err := fx.sched.Schedule(ctx, sharedClaim)
						results[slot] = newRaceResult(res, err, "")
					}(idx)
				}
				close(start)
				wg.Wait()
				By("verifying single reservation and strict outcome classes")

				successCount := 0
				for _, res := range results {
					if res.err == nil {
						Expect(res.runnerName).Should(Equal("runner-1"))
						successCount++
					} else {
						Expect(res.runnerName).Should(BeEmpty())
						Expect(apierrors.IsConflict(res.err) || IsNoAvailableRunner(res.err)).Should(BeTrue(),
							fmt.Sprintf("unexpected error: %v", res.err))
					}
				}
				Expect(successCount).Should(BeNumerically(">=", 1))
				resByClaim, err := reservationsByClaim(ctx, fx.live)
				Expect(err).ShouldNot(HaveOccurred())
				Expect(resByClaim).Should(Equal(map[string][]string{"tenant-a/claim-shared": {"runner-1"}}))
				defects, err := checkReservationIntegrity(ctx, fx.live, pipelineOf)
				Expect(err).ShouldNot(HaveOccurred())
				Expect(defects).Should(BeEmpty())
			})
	})

	When("64 distinct Claims race for one free Runner", func() {
		It("should assign the Runner to exactly one winner and return Conflict or ErrNoAvailableRunner to the other 63",
			MustPassRepeatedly(5), SpecTimeout(raceSpecTimeout), func(ctx SpecContext) {
				By("seeding one free Runner and 64 distinct pending Claims")
				r1 := newRunner("runner-1", testNamespace, []string{testFlavor})
				fx := newChaosFixture(ctx, testNamespace, 13, &r1)
				DeferCleanup(func() { dumpCallLogsOnFailure([]*chaosFixture{fx}) })
				claimsList, pipelineOf := newRaceClaims("claim-%02d", raceGoroutines)
				results := make([]raceResult, raceGoroutines)
				var wg sync.WaitGroup
				start := make(chan struct{})
				By("running 64 concurrent Schedule calls for one Runner")
				for idx := range raceGoroutines {
					wg.Add(1)
					go func(slot int) {
						defer wg.Done()
						defer GinkgoRecover()
						if !waitStartBarrier(ctx, start) {
							return
						}
						res, err := fx.sched.Schedule(ctx, claimsList[slot])
						results[slot] = newRaceResult(res, err, claimKey(claimsList[slot]))
					}(idx)
				}
				close(start)
				wg.Wait()
				By("verifying single winner and strict outcome classes")

				winnerCount := 0
				winnerKey := ""
				for _, res := range results {
					if res.err == nil {
						Expect(res.runnerName).Should(Equal("runner-1"))
						winnerCount++
						winnerKey = res.claimKey
					} else {
						Expect(res.runnerName).Should(BeEmpty())
						Expect(apierrors.IsConflict(res.err) || IsNoAvailableRunner(res.err)).Should(BeTrue(),
							fmt.Sprintf("unexpected error for %s: %v", res.claimKey, res.err))
					}
				}
				Expect(winnerCount).Should(Equal(1))
				Expect(winnerKey).ShouldNot(BeEmpty())
				resByClaim, err := reservationsByClaim(ctx, fx.live)
				Expect(err).ShouldNot(HaveOccurred())
				Expect(resByClaim).Should(Equal(map[string][]string{winnerKey: {"runner-1"}}))
				defects, err := checkReservationIntegrity(ctx, fx.live, pipelineOf)
				Expect(err).ShouldNot(HaveOccurred())
				Expect(defects).Should(BeEmpty())
			})
	})

	When("neighbor writers modify annotations and Ready status while Claims schedule", func() {
		It("should preserve every neighbor-reported annotation and maintain reservation invariants",
			MustPassRepeatedly(5), SpecTimeout(raceSpecTimeout), func(ctx SpecContext) {
				By("seeding 16 free Runners and 32 distinct pending Claims")
				runnerObjs := newRaceRunners("runner-%02d", 16)
				fx := newChaosFixture(ctx, testNamespace, 14, runnerObjs...)
				DeferCleanup(func() { dumpCallLogsOnFailure([]*chaosFixture{fx}) })
				claimsList, pipelineOf := newRaceClaims("claim-%02d", 32)
				schedResults := make([]raceResult, 32)
				stopNeighbors := make(chan struct{})
				var schedWg sync.WaitGroup
				var neighborWg sync.WaitGroup
				start := make(chan struct{})

				By("running concurrent Scheduler workers alongside annotation writers and Ready flippers")
				for idx := range 32 {
					schedWg.Add(1)
					go func(slot int) {
						defer schedWg.Done()
						defer GinkgoRecover()
						if !waitStartBarrier(ctx, start) {
							return
						}
						res, err := scheduleRetryingConflict(ctx, &fx.sched, claimsList[slot])
						schedResults[slot] = newRaceResult(res, err, claimKey(claimsList[slot]))
					}(idx)
				}
				var mu sync.Mutex
				var records []annotationRecord
				var flips atomic.Int64
				recordAnnotation := func(rec annotationRecord) {
					mu.Lock()
					records = append(records, rec)
					mu.Unlock()
				}

				for gidx := range 4 {
					neighborWg.Add(1)
					go func() {
						defer neighborWg.Done()
						defer GinkgoRecover()
						runUpdateAnnotationNeighbor(
							ctx, start, stopNeighbors, fx.live, gidx, recordAnnotation,
						)
					}()
				}
				for gidx := range 4 {
					neighborWg.Add(1)
					go func() {
						defer neighborWg.Done()
						defer GinkgoRecover()
						runPatchAnnotationNeighbor(
							ctx, start, stopNeighbors, fx.live, gidx, recordAnnotation,
						)
					}()
				}
				for range 4 {
					neighborWg.Add(1)
					go func() {
						defer neighborWg.Done()
						defer GinkgoRecover()
						if !waitStartBarrier(ctx, start) {
							return
						}
						for iter := 0; iter < raceNeighborIterations && !shouldStop(ctx, stopNeighbors); iter++ {
							if flipRunnerReadyWithRetry(
								ctx, fx.live, fmt.Sprintf("runner-%02d", iter%16),
							) {
								flips.Add(1)
							}
						}
					}()
				}

				close(start)
				schedWg.Wait()
				By("letting the neighbors make progress, so the annotation check cannot hold vacuously")
				Eventually(func() int {
					mu.Lock()
					defer mu.Unlock()
					return len(records)
				}).WithContext(ctx).WithTimeout(10*time.Second).Should(
					BeNumerically(">", 0), "no neighbor annotation was written",
				)
				Eventually(flips.Load).WithContext(ctx).WithTimeout(10*time.Second).Should(
					BeNumerically(">", 0), "no neighbor flipped a Runner's Ready condition",
				)
				close(stopNeighbors)
				neighborWg.Wait()
				By("verifying reservation invariants and zero lost neighbor annotations after quiescence")
				successes := map[string]string{}
				for _, res := range schedResults {
					if res.err != nil {
						Expect(isAllowedRaceOutcome(res.err)).Should(BeTrue(),
							fmt.Sprintf("unexpected error for %s: %v", res.claimKey, res.err))
					} else if res.claimKey != "" {
						successes[res.claimKey] = res.runnerName
					}
				}
				// Non-vacuous success floor: at least one Claim must have been scheduled.
				Expect(successes).ShouldNot(
					BeEmpty(),
					"no Claim was scheduled; the invariants held vacuously",
				)
				assertRaceInvariants(ctx, fx.live, successes, pipelineOf, 0)
				for _, rec := range records {
					stored := getRunner(ctx, fx.live, rec.runnerName, testNamespace)
					Expect(stored.Annotations[rec.key]).Should(Equal(rec.val),
						fmt.Sprintf("annotation %s on %s lost", rec.key, rec.runnerName))
				}
			})
	})

	When("neighbors release and delete reserved Runners while adding fresh Ready Runners during scheduling", func() {
		It("should never let a released Runner reappear, never assign two Runners to one "+
			"Claim, and account for every reservation",
			MustPassRepeatedly(5), SpecTimeout(raceSpecTimeout), func(ctx SpecContext) {
				By("seeding 8 initial free Runners and 64 distinct pending Claims")
				runnerObjs := newRaceRunners("runner-init-%d", 8)
				fx := newChaosFixture(ctx, testNamespace, 15, runnerObjs...)
				DeferCleanup(func() { dumpCallLogsOnFailure([]*chaosFixture{fx}) })
				fx.chaos.SetListOrder(orderShuffled)

				claimsList, pipelineOf := newRaceClaims("claim-%02d", raceGoroutines)

				schedResults := make([]raceResult, raceGoroutines)
				stopNeighbors := make(chan struct{})
				start := make(chan struct{})
				var schedWg sync.WaitGroup
				var neighborWg sync.WaitGroup
				By("running concurrent Scheduler workers alongside deleter and adder neighbors")
				for idx := range raceGoroutines {
					schedWg.Add(1)
					go func(slot int) {
						defer schedWg.Done()
						defer GinkgoRecover()
						if !waitStartBarrier(ctx, start) {
							return
						}
						res, err := fx.sched.Schedule(ctx, claimsList[slot])
						schedResults[slot] = newRaceResult(res, err, claimKey(claimsList[slot]))
					}(idx)
				}

				var delMu sync.Mutex
				deletedByRunner := map[string]string{}
				var created atomic.Int64
				deletedAny := func() bool {
					delMu.Lock()
					defer delMu.Unlock()
					return len(deletedByRunner) > 0
				}

				for range 4 {
					neighborWg.Add(1)
					go func() {
						defer neighborWg.Done()
						defer GinkgoRecover()
						if !waitStartBarrier(ctx, start) {
							return
						}
						// The cap bounds the volume, but a deleter keeps going until some deletion
						// has happened: on a zero-latency fake client it could otherwise burn all
						// its iterations before any Claim reserved a Runner.
						for iter := 0; (iter < raceNeighborIterations || !deletedAny()) &&
							!shouldStop(ctx, stopNeighbors); iter++ {
							rl := maykonfluxcidevv1alpha1.RunnerList{}
							if err := fx.live.List(ctx, &rl); err != nil {
								continue
							}
							for _, item := range rl.Items {
								if item.Spec.InUseBy == nil {
									continue
								}
								ck, deleted := releaseRunnerWithRetry(
									ctx, fx.live, item.Name, testNamespace,
								)
								if deleted {
									delMu.Lock()
									deletedByRunner[item.Name] = ck
									delMu.Unlock()
								}
							}
						}
					}()
				}

				for gidx := range 4 {
					neighborWg.Add(1)
					go func(g int) {
						defer neighborWg.Done()
						defer GinkgoRecover()
						if !waitStartBarrier(ctx, start) {
							return
						}
						for iter := 0; iter < raceNeighborIterations && !shouldStop(ctx, stopNeighbors); iter++ {
							name := fmt.Sprintf("added-runner-%d-%d", g, iter)
							rnr := newRunner(name, testNamespace, []string{testFlavor})
							if err := fx.live.Create(ctx, &rnr); err == nil {
								created.Add(1)
							}
						}
					}(gidx)
				}

				close(start)
				schedWg.Wait()
				By("letting the neighbors make progress, so the reappearance check cannot hold vacuously")
				Eventually(deletedAny).WithContext(ctx).WithTimeout(10*time.Second).Should(
					BeTrue(), "no reserved Runner was deleted",
				)
				Eventually(created.Load).WithContext(ctx).WithTimeout(10*time.Second).Should(
					BeNumerically(">", 0), "no Runner was added",
				)
				close(stopNeighbors)
				neighborWg.Wait()
				By("verifying deleted Runners stay absent and reservation invariants hold after quiescence")
				for _, res := range schedResults {
					if res.err != nil {
						Expect(isAllowedRaceOutcome(res.err, isRunnerNotFound)).Should(BeTrue(),
							fmt.Sprintf("unexpected error for %s: %v", res.claimKey, res.err))
					}
				}
				for name := range deletedByRunner {
					stored := maykonfluxcidevv1alpha1.Runner{}
					err := fx.live.Get(ctx, client.ObjectKey{Name: name, Namespace: testNamespace}, &stored)
					Expect(apierrors.IsNotFound(err)).Should(BeTrue(),
						fmt.Sprintf("deleted runner %s still exists", name))
				}
				successes := map[string]string{}
				for _, res := range schedResults {
					if res.err == nil && res.claimKey != "" {
						successes[res.claimKey] = res.runnerName
					}
				}
				// Non-vacuous success floor: at least one Claim must have been scheduled.
				Expect(successes).ShouldNot(
					BeEmpty(),
					"no Claim was scheduled; the invariants held vacuously",
				)
				assertRaceInvariants(ctx, fx.live, successes, pipelineOf, len(deletedByRunner))
			})
	})

	When("multiple Scheduler replicas race the same Claims over one free Runner", func() {
		DescribeTable("should assign the sole Runner once across all replicas",
			func(ctx SpecContext, replicas int) {
				By("seeding one free Runner across replicas and 8 distinct pending Claims")
				r1 := newRunner("runner-1", testNamespace, []string{testFlavor})
				rfs := newChaosReplicas(ctx, testNamespace, replicas, 16, &r1)
				DeferCleanup(func() { dumpCallLogsOnFailure(rfs) })
				for _, fx := range rfs {
					fx.chaos.SetListOrder(orderShuffled)
				}
				claimsList, pipelineOf := newRaceClaims("claim-%d", 8)
				results := make([]raceResult, replicas*8)
				start := make(chan struct{})
				var wg sync.WaitGroup
				By("running concurrent Schedule calls from all replicas")
				for ridx := range replicas {
					for cidx := range 8 {
						slot := ridx*8 + cidx
						wg.Add(1)
						go func(s int, replicaIdx int, claimIdx int) {
							defer wg.Done()
							defer GinkgoRecover()
							if !waitStartBarrier(ctx, start) {
								return
							}
							res, err := rfs[replicaIdx].sched.Schedule(ctx, claimsList[claimIdx])
							results[s] = newRaceResult(res, err, claimKey(claimsList[claimIdx]))
						}(slot, ridx, cidx)
					}
				}
				close(start)
				wg.Wait()
				By("verifying the sole Runner is reserved for the single winning Claim")
				var winnerKey string
				for _, res := range results {
					if res.err == nil {
						Expect(res.runnerName).Should(Equal("runner-1"))
						if winnerKey == "" {
							winnerKey = res.claimKey
						} else {
							Expect(res.claimKey).Should(Equal(winnerKey))
						}
					} else {
						Expect(isAllowedRaceOutcome(res.err)).Should(BeTrue(),
							fmt.Sprintf("unexpected error for %s: %v", res.claimKey, res.err))
					}
				}
				Expect(winnerKey).ShouldNot(BeEmpty())
				resByClaim, err := reservationsByClaim(ctx, rfs[0].live)
				Expect(err).ShouldNot(HaveOccurred())
				Expect(resByClaim).Should(Equal(map[string][]string{winnerKey: {"runner-1"}}))
				defects, err := checkReservationIntegrity(ctx, rfs[0].live, pipelineOf)
				Expect(err).ShouldNot(HaveOccurred())
				Expect(defects).Should(BeEmpty())
			},
			Entry("2 replicas", MustPassRepeatedly(5), SpecTimeout(raceSpecTimeout), 2),
			Entry("4 replicas", MustPassRepeatedly(5), SpecTimeout(raceSpecTimeout), 4),
		)
	})

	When("multiple Scheduler replicas schedule partitioned Claims over a shared Runner pool", func() {
		DescribeTable("should preserve all reservation invariants under multi-Runner replica contention",
			func(ctx SpecContext, replicas int) {
				By("seeding 8 free Runners across replicas and 32 partitioned Claims")
				runnerObjs := newRaceRunners("runner-%d", 8)
				rfs := newChaosReplicas(ctx, testNamespace, replicas, 17, runnerObjs...)
				DeferCleanup(func() { dumpCallLogsOnFailure(rfs) })
				for _, fx := range rfs {
					fx.chaos.SetListOrder(orderShuffled)
				}
				claimsList, pipelineOf := newRaceClaims("claim-%02d", 32)
				const maxConflictRetries = 10
				results := make([]raceResult, 32)
				start := make(chan struct{})
				var wg sync.WaitGroup
				By("running concurrent partitioned replicas with sequential Conflict retries")
				for ridx := range replicas {
					wg.Add(1)
					go func(replicaIdx int) {
						defer wg.Done()
						defer GinkgoRecover()
						if !waitStartBarrier(ctx, start) {
							return
						}
						for cidx := range 32 {
							if cidx%replicas != replicaIdx {
								continue
							}
							var lastRes *maykonfluxcidevv1alpha1.Runner
							var lastErr error
							for range maxConflictRetries + 1 {
								if ctx.Err() != nil {
									break
								}
								lastRes, lastErr = rfs[replicaIdx].sched.Schedule(ctx, claimsList[cidx])
								if !apierrors.IsConflict(lastErr) {
									break
								}
							}
							results[cidx] = newRaceResult(lastRes, lastErr, claimKey(claimsList[cidx]))
						}
					}(ridx)
				}
				close(start)
				wg.Wait()
				By("verifying all 8 Runners are reserved with intact invariants")
				successes := map[string]string{}
				for _, res := range results {
					if res.err != nil {
						Expect(isAllowedRaceOutcome(res.err)).Should(BeTrue(),
							fmt.Sprintf("unexpected error for %s: %v", res.claimKey, res.err))
					} else if res.claimKey != "" {
						successes[res.claimKey] = res.runnerName
					}
				}
				Expect(successes).Should(HaveLen(8))
				assertRaceInvariants(ctx, rfs[0].live, successes, pipelineOf, 0)
			},
			Entry("2 replicas", MustPassRepeatedly(5), SpecTimeout(raceSpecTimeout), 2),
			Entry("4 replicas", MustPassRepeatedly(5), SpecTimeout(raceSpecTimeout), 4),
		)
	})

	When("contexts are canceled at random points during concurrent scheduling", func() {
		It("should uphold all invariants and leave no goroutine behind",
			MustPassRepeatedly(5), SpecTimeout(raceSpecTimeout), func(ctx SpecContext) {
				By("capturing goroutine baseline and seeding 16 Runners with 64 Claims")
				baseline := gleak.Goroutines()
				runnerObjs := newRaceRunners("runner-%02d", 16)
				fx := newChaosFixture(ctx, testNamespace, 18, runnerObjs...)
				DeferCleanup(func() { dumpCallLogsOnFailure([]*chaosFixture{fx}) })
				fx.chaos.SetListOrder(orderShuffled)

				claimsList, pipelineOf := newRaceClaims("claim-%02d", raceGoroutines)

				seedRnd := newSeededRand(18, propStream)
				cancelModes := make([]int, raceGoroutines)
				for idx := range raceGoroutines {
					cancelModes[idx] = seedRnd.IntN(4)
				}

				schedResults := make([]raceResult, raceGoroutines)
				start := make(chan struct{})
				var wg sync.WaitGroup
				By("running 64 concurrent Schedule calls under mixed cancellation modes")
				for idx := range raceGoroutines {
					wg.Add(1)
					go func(slot int) {
						defer wg.Done()
						defer GinkgoRecover()
						mode := cancelModes[slot]
						var schedCtx context.Context
						var cancelFn context.CancelFunc
						switch mode {
						case 0:
							cancelCtx, c := context.WithCancel(ctx)
							c()
							schedCtx = cancelCtx
							cancelFn = c
						case 1:
							deadlineCtx, c := context.WithDeadline(
								ctx, time.Now().Add(-time.Second),
							)
							schedCtx = deadlineCtx
							cancelFn = c
						case 2:
							cancelCtx, c := context.WithCancel(ctx)
							schedCtx = cancelCtx
							cancelFn = c
							wg.Add(1)
							go func() {
								defer wg.Done()
								defer GinkgoRecover()
								select {
								case <-start:
									c()
								case <-ctx.Done():
								}
							}()
						default:
							schedCtx = ctx
						}
						select {
						case <-start:
						case <-ctx.Done():
							if cancelFn != nil {
								cancelFn()
							}
							return
						}
						if cancelFn != nil {
							defer cancelFn()
						}
						res, err := fx.sched.Schedule(schedCtx, claimsList[slot])
						schedResults[slot] = newRaceResult(res, err, claimKey(claimsList[slot]))
					}(idx)
				}
				close(start)
				wg.Wait()
				By("verifying reservation invariants and zero leaked goroutines")
				successes := map[string]string{}
				for _, res := range schedResults {
					if res.err != nil {
						Expect(isAllowedRaceOutcome(res.err, isContextErr)).Should(BeTrue(),
							fmt.Sprintf("unexpected error for %s: %v", res.claimKey, res.err))
					} else if res.claimKey != "" {
						successes[res.claimKey] = res.runnerName
					}
				}
				// Non-vacuous success floor: seed 18 with propStream yields 14 uncanceled
				// slots (mode == 3), so at least one Claim must have been scheduled.
				Expect(successes).ShouldNot(
					BeEmpty(),
					"no Claim was scheduled; the invariants held vacuously",
				)
				assertRaceInvariants(ctx, fx.live, successes, pipelineOf, 0)
				Eventually(gleak.Goroutines).WithContext(ctx).WithTimeout(5 * time.Second).ShouldNot(
					gleak.HaveLeaked(gleak.IgnoringGoroutines(baseline),
						gleak.IgnoringInBacktrace("github.com/onsi/ginkgo/v2")))
			})
	})
})
