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
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	maykonfluxcidevv1alpha1 "github.com/konflux-ci/may/api/v1alpha1"
)

// dumpCallLogsOnFailure prints captured call logs for each fixture
// when the current spec has failed, panicked, been interrupted, aborted,
// or timed out; it does nothing when the spec passed.
func dumpCallLogsOnFailure(fixtures []*chaosFixture) {
	GinkgoHelper()
	// Only emit logs for failed specs; passing specs return immediately.
	if !CurrentSpecReport().Failed() {
		return
	}
	for idx, fx := range fixtures {
		entries := fx.chaos.Calls()
		GinkgoWriter.Printf("[race] replica %d call log (%d entries):\n", idx, len(entries))
		for _, entry := range entries {
			GinkgoWriter.Printf("  %s %s err=%v\n", entry.Op, entry.Key, entry.Err)
		}
	}
}

// assertRaceInvariants verifies after a concurrent race test that every Claim
// holds at most one Runner, live plus deleted reservations match successes, and
// checkReservationIntegrity reports no defects.
func assertRaceInvariants(
	ctx context.Context,
	live client.Client,
	successes map[string]string,
	pipelineOf map[string]string,
	deletedReservations int,
) {
	GinkgoHelper()
	resByClaim, err := reservationsByClaim(ctx, live)
	Expect(err).ShouldNot(HaveOccurred())
	totalLiveReserved := 0
	for ck, names := range resByClaim {
		Expect(names).Should(HaveLen(1))
		totalLiveReserved += len(names)
		if wantRunner, ok := successes[ck]; ok {
			Expect(names[0]).Should(Equal(wantRunner))
		}
	}
	Expect(totalLiveReserved + deletedReservations).Should(Equal(len(successes)))
	defects, err := checkReservationIntegrity(ctx, live, pipelineOf)
	Expect(err).ShouldNot(HaveOccurred())
	Expect(defects).Should(BeEmpty())
}

// isRunnerNotFound reports whether err is a Kubernetes 404 NotFound error
// referring to a Runner object.
func isRunnerNotFound(err error) bool {
	if !apierrors.IsNotFound(err) {
		return false
	}
	var statusErr apierrors.APIStatus
	if !errors.As(err, &statusErr) || statusErr.Status().Details == nil {
		return false
	}
	detail := statusErr.Status().Details
	return detail.Kind == "runners" ||
		strings.HasPrefix(detail.Name, "runner-") ||
		strings.HasPrefix(detail.Name, "added-runner-")
}

// isContextErr reports whether err is context.Canceled or context.DeadlineExceeded.
func isContextErr(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// raceConflictRetries bounds scheduleRetryingConflict so a Scheduler that always conflicts still returns.
const raceConflictRetries = 1000

// scheduleRetryingConflict calls Schedule again after a Conflict, the way the Claim reconciler requeues,
// until it gets another outcome, ctx ends, or raceConflictRetries attempts are spent. Neighbor writers
// stop after raceNeighborIterations, so a healthy Scheduler gets through long before the cap.
func scheduleRetryingConflict(
	ctx context.Context,
	sched *Scheduler,
	c maykonfluxcidevv1alpha1.Claim,
) (*maykonfluxcidevv1alpha1.Runner, error) {
	for attempt := 1; ; attempt++ {
		res, err := sched.Schedule(ctx, c)
		if !apierrors.IsConflict(err) || ctx.Err() != nil || attempt == raceConflictRetries {
			return res, err
		}
	}
}

// flipRunnerReadyWithRetry calls flipRunnerReady in a loop until it succeeds,
// returns a non-Conflict error, or ctx is canceled. It reports whether the flip
// was persisted.
func flipRunnerReadyWithRetry(ctx context.Context, live client.Client, name string) bool {
	for {
		if ctx.Err() != nil {
			return false
		}
		err := flipRunnerReady(ctx, live, name)
		if !apierrors.IsConflict(err) {
			return err == nil
		}
	}
}

// releaseRunnerWithRetry clears finalizers and deletes a reserved Runner,
// retrying on Conflict until it deletes the Runner, observes it unreserved or
// gone, or ctx ends. Returns the releasing Claim's key and true on deletion.
// In a race test, deleting a Runner while ten goroutines are still fighting over
// it takes a little patience and a lot of Conflict retries.
func releaseRunnerWithRetry(
	ctx context.Context,
	live client.Client,
	name string,
	ns string,
) (string, bool) {
	for {
		if ctx.Err() != nil {
			return "", false
		}
		stored := maykonfluxcidevv1alpha1.Runner{}
		err := live.Get(ctx, client.ObjectKey{Name: name, Namespace: ns}, &stored)
		if err != nil {
			return "", false
		}
		if stored.Spec.InUseBy == nil {
			return "", false
		}
		ck := stored.Spec.InUseBy.Namespace + "/" + stored.Spec.InUseBy.Name
		if len(stored.Finalizers) > 0 {
			stored.Finalizers = nil
			if err := live.Update(ctx, &stored); err != nil {
				if apierrors.IsConflict(err) {
					continue
				}
				return "", false
			}
		}
		if err := live.Delete(ctx, &stored); err == nil {
			return ck, true
		}
		return "", false
	}
}

// newRaceRunners creates count Ready Runners named with fmt.Sprintf(format, idx).
func newRaceRunners(format string, count int) []client.Object {
	objs := make([]client.Object, 0, count)
	for idx := range count {
		rnr := newRunner(fmt.Sprintf(format, idx), testNamespace, []string{testFlavor})
		objs = append(objs, &rnr)
	}
	return objs
}

// newRaceClaims creates count pending Claims named with fmt.Sprintf(format, idx)
// and returns them alongside a map from each Claim's key to its expected pipeline label.
func newRaceClaims(format string, count int) ([]maykonfluxcidevv1alpha1.Claim, map[string]string) {
	claims := make([]maykonfluxcidevv1alpha1.Claim, count)
	pipelineOf := make(map[string]string, count)
	for idx := range count {
		name := fmt.Sprintf(format, idx)
		cl := newClaim(name, testNamespace, testFlavor, withClaimPipeline("pipe-"+name))
		claims[idx] = cl
		pipelineOf[claimKey(cl)] = "pipe-" + name
	}
	return claims, pipelineOf
}

// raceResult records the outcome of a single concurrent Schedule call.
type raceResult struct {
	runnerName string
	err        error
	claimKey   string
}

// newRaceResult constructs a raceResult from a Schedule return pair and Claim key.
func newRaceResult(
	res *maykonfluxcidevv1alpha1.Runner,
	err error,
	ck string,
) raceResult {
	name := ""
	if res != nil {
		name = res.Name
	}
	return raceResult{runnerName: name, err: err, claimKey: ck}
}

// waitStartBarrier blocks until start is closed (returning true) or ctx is done
// (returning false), synchronizing concurrent worker goroutines.
func waitStartBarrier(ctx context.Context, start <-chan struct{}) bool {
	select {
	case <-start:
		return true
	case <-ctx.Done():
		return false
	}
}

// shouldStop performs a non-blocking check returning true when either stop is
// closed or ctx is done.
func shouldStop(ctx context.Context, stop <-chan struct{}) bool {
	select {
	case <-stop:
		return true
	case <-ctx.Done():
		return true
	default:
		return false
	}
}

// annotationRecord tracks a neighbor writer's successfully persisted annotation
// so the test can verify it was not clobbered by concurrent scheduling.
type annotationRecord struct {
	runnerName string
	key        string
	val        string
}

// annotateRunnerWithUpdate sets annotation key=val on runnerName using Get and
// Update, retrying on Conflict until it succeeds, hits another error, or stop/ctx fires.
func annotateRunnerWithUpdate(
	ctx context.Context,
	stop <-chan struct{},
	live client.Client,
	runnerName string,
	key string,
	val string,
) bool {
	for !shouldStop(ctx, stop) {
		stored := maykonfluxcidevv1alpha1.Runner{}
		if err := live.Get(ctx, client.ObjectKey{
			Name: runnerName, Namespace: testNamespace,
		}, &stored); err != nil {
			return false
		}
		if stored.Annotations == nil {
			stored.Annotations = map[string]string{}
		}
		stored.Annotations[key] = val
		err := live.Update(ctx, &stored)
		if err == nil {
			return true
		}
		if !apierrors.IsConflict(err) {
			return false
		}
	}
	return false
}

// runUpdateAnnotationNeighbor runs a background worker that repeatedly annotates
// Runners via Update and passes each persisted annotation to record.
func runUpdateAnnotationNeighbor(
	ctx context.Context,
	start <-chan struct{},
	stop <-chan struct{},
	live client.Client,
	workerID int,
	record func(annotationRecord),
) {
	if !waitStartBarrier(ctx, start) {
		return
	}
	for iter := 0; iter < raceNeighborIterations && !shouldStop(ctx, stop); iter++ {
		runnerName := fmt.Sprintf("runner-%02d", iter%16)
		key := fmt.Sprintf("neighbor/u-%d-%d", workerID, iter)
		val := fmt.Sprintf("%d-%d", workerID, iter)
		if annotateRunnerWithUpdate(ctx, stop, live, runnerName, key, val) {
			record(annotationRecord{
				runnerName: runnerName, key: key, val: val,
			})
		}
	}
}

// runPatchAnnotationNeighbor runs a background worker that repeatedly annotates
// Runners via MergeFrom Patch and passes each persisted annotation to record.
func runPatchAnnotationNeighbor(
	ctx context.Context,
	start <-chan struct{},
	stop <-chan struct{},
	live client.Client,
	workerID int,
	record func(annotationRecord),
) {
	if !waitStartBarrier(ctx, start) {
		return
	}
	for iter := 0; iter < raceNeighborIterations && !shouldStop(ctx, stop); iter++ {
		runnerName := fmt.Sprintf("runner-%02d", iter%16)
		stored := maykonfluxcidevv1alpha1.Runner{}
		if err := live.Get(ctx, client.ObjectKey{
			Name: runnerName, Namespace: testNamespace,
		}, &stored); err != nil {
			continue
		}
		base := stored.DeepCopy()
		key := fmt.Sprintf("neighbor/p-%d-%d", workerID, iter)
		val := fmt.Sprintf("%d-%d", workerID, iter)
		if stored.Annotations == nil {
			stored.Annotations = map[string]string{}
		}
		stored.Annotations[key] = val
		if err := live.Patch(ctx, &stored, client.MergeFrom(base)); err == nil {
			record(annotationRecord{
				runnerName: runnerName, key: key, val: val,
			})
		}
	}
}
