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
	"math"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"k8s.io/apimachinery/pkg/util/validation/field"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	maykonfluxcidevv1alpha1 "github.com/konflux-ci/may/api/v1alpha1"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ client.Client = (*ChaosClient)(nil)

// unregisteredRuntimeObj is a minimal runtime.Object intentionally omitted from
// the test scheme to exercise kindOf's fallback path.
type unregisteredRuntimeObj struct {
	metav1.TypeMeta `json:",inline"`
}

// DeepCopyObject implements runtime.Object for unregisteredRuntimeObj.
func (u *unregisteredRuntimeObj) DeepCopyObject() runtime.Object {
	out := *u
	return &out
}

// newChaosTestScheme builds a runtime.Scheme with corev1 and MAY v1alpha1 types
// registered for ChaosClient self-tests.
func newChaosTestScheme() *runtime.Scheme {
	scheme := runtime.NewScheme()
	Expect(corev1.AddToScheme(scheme)).Should(Succeed())
	Expect(maykonfluxcidevv1alpha1.AddToScheme(scheme)).Should(Succeed())
	return scheme
}

// newChaosTestLive builds a fake controller-runtime client seeded with objs,
// a Pod status subresource, and a spec.nodeName field index.
func newChaosTestLive(objs ...client.Object) client.WithWatch {
	mapper := apimeta.NewDefaultRESTMapper([]schema.GroupVersion{corev1.SchemeGroupVersion})
	mapper.Add(corev1.SchemeGroupVersion.WithKind("Pod"), apimeta.RESTScopeNamespace)
	return fake.NewClientBuilder().WithScheme(newChaosTestScheme()).
		WithRESTMapper(mapper).
		WithStatusSubresource(&corev1.Pod{}, &maykonfluxcidevv1alpha1.Runner{}).
		WithIndex(&corev1.Pod{}, "spec.nodeName", func(o client.Object) []string {
			return []string{o.(*corev1.Pod).Spec.NodeName}
		}).WithObjects(objs...).Build()
}

// newChaosTestTwinFactory returns a chaosTwinFactory that constructs snapshot
// twins with the same scheme and indexes as newChaosTestLive.
func newChaosTestTwinFactory() chaosTwinFactory {
	return func(mirrored ...client.Object) client.WithWatch {
		return newChaosTestLive(mirrored...)
	}
}

// newTestPod constructs a minimal Pod fixture for ChaosClient self-tests.
func newTestPod(name, ns, nodeName string, phase corev1.PodPhase) *corev1.Pod { //nolint:unparam
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns},
		Spec:       corev1.PodSpec{NodeName: nodeName},
		Status:     corev1.PodStatus{Phase: phase},
	}
}

// setPodLabel sets label key=val on p, initializing p.Labels if nil.
func setPodLabel(p *corev1.Pod, key, val string) {
	if p.Labels == nil {
		p.Labels = map[string]string{}
	}
	p.Labels[key] = val
}

// newFiveTestPods returns five pending Pods split across node-a and node-b for
// list-ordering and selector tests.
func newFiveTestPods() []client.Object {
	return []client.Object{
		newTestPod("pod-1", "ns-a", "node-a", corev1.PodPending),
		newTestPod("pod-2", "ns-a", "node-a", corev1.PodPending),
		newTestPod("pod-3", "ns-a", "node-a", corev1.PodPending),
		newTestPod("pod-4", "ns-a", "node-b", corev1.PodPending),
		newTestPod("pod-5", "ns-a", "node-b", corev1.PodPending),
	}
}

// podNames extracts the Name of each Pod in pl in slice order.
func podNames(pl *corev1.PodList) []string {
	out := make([]string, len(pl.Items))
	for i, p := range pl.Items {
		out[i] = p.Name
	}
	return out
}

// statusDetails asserts that err implements apierrors.APIStatus with non-nil
// Details and returns those Details.
func statusDetails(err error) *metav1.StatusDetails {
	GinkgoHelper()
	var statusErr apierrors.APIStatus
	Expect(errors.As(err, &statusErr)).Should(BeTrue())
	details := statusErr.Status().Details
	Expect(details).ShouldNot(BeNil())
	return details
}

var _ = Describe("ChaosClient", Label("chaos-client"), func() {
	When("constructing fault rules and hooks with invalid arguments", func() {
		DescribeTable("should panic with the documented message",
			func(fn func(), wantMsg string) {
				Expect(fn).Should(PanicWith(Equal(wantMsg)))
			},
			Entry("failNth unknown op Watch", func() { failNth(chaosOp("Watch"), 1) },
				`chaos client: unknown operation "Watch"`),
			Entry("failNth empty op", func() { failNth(chaosOp(""), 1) },
				`chaos client: unknown operation ""`),
			Entry("failNth lowercase get", func() { failNth(chaosOp("get"), 1) },
				`chaos client: unknown operation "get"`),
			Entry("failNth dotted Status.Update", func() { failNth(chaosOp("Status.Update"), 1) },
				`chaos client: unknown operation "Status.Update"`),
			Entry("failNth n=0", func() { failNth(opGet, 0) },
				`chaos client: call number 0 is below 1`),
			Entry("failNth n=-3", func() { failNth(opUpdate, -3) },
				`chaos client: call number -3 is below 1`),
			Entry("failMatching unknown op DeleteAllOf", func() { failMatching(chaosOp("DeleteAllOf"), nil) },
				`chaos client: unknown operation "DeleteAllOf"`),
			Entry("failWithProbability unknown op Apply", func() { failWithProbability(chaosOp("Apply"), 0.5) },
				`chaos client: unknown operation "Apply"`),
			Entry("failWithProbability p=-0.01", func() { failWithProbability(opList, -0.01) },
				`chaos client: probability -0.01 is outside [0,1]`),
			Entry("failWithProbability p=1.01", func() { failWithProbability(opList, 1.01) },
				`chaos client: probability 1.01 is outside [0,1]`),
			Entry("failWithProbability p=NaN", func() { failWithProbability(opList, math.NaN()) },
				`chaos client: probability NaN is outside [0,1]`),
			Entry("failWithProbability p=+Inf", func() { failWithProbability(opList, math.Inf(1)) },
				`chaos client: probability +Inf is outside [0,1]`),
			Entry("beforeNth unknown op checked before n=0", func() { beforeNth(chaosOp("Watch"), 0, func(chaosCall) {}) },
				`chaos client: unknown operation "Watch"`),
			Entry("beforeNth n=0", func() { beforeNth(opUpdate, 0, func(chaosCall) {}) },
				`chaos client: call number 0 is below 1`),
			Entry("afterNth n=-1", func() { afterNth(opDelete, -1, func(chaosCall) {}) },
				`chaos client: call number -1 is below 1`),
		)

		It("should accept boundary inputs n=1, p=0, p=1 and all seven known operations", func() {
			allOps := []chaosOp{opGet, opList, opCreate, opUpdate, opPatch, opDelete, opStatusUpdate}
			for _, op := range allOps {
				func(currOp chaosOp) {
					Expect(func() { failNth(currOp, 1) }).ShouldNot(Panic())
				}(op)
			}
			Expect(func() { failWithProbability(opList, 0) }).ShouldNot(Panic())
			Expect(func() { failWithProbability(opList, 1) }).ShouldNot(Panic())
		})
	})

	When("formatting default injected errors and ready-made Kubernetes API errors", func() {
		DescribeTable("should format injectedErrorMessage with operation, call number, and key or kind fallback",
			func(call chaosCall, wantMsg string) {
				Expect(injectedErrorMessage(call)).Should(Equal(wantMsg))
			},
			Entry("Update with namespaced key",
				chaosCall{Op: opUpdate, N: 2, Kind: "ConfigMap",
					Key: client.ObjectKey{Namespace: "ns-a", Name: "cm-1"}},
				"chaos: injected Update failure #2 for ns-a/cm-1"),
			Entry("Get with cluster-scoped key",
				chaosCall{Op: opGet, N: 1, Kind: "Namespace", Key: client.ObjectKey{Name: "tenant-a"}},
				"chaos: injected Get failure #1 for /tenant-a"),
			Entry("List with empty key falls back to Kind",
				chaosCall{Op: opList, N: 3, Kind: "ConfigMapList"},
				"chaos: injected List failure #3 for ConfigMapList"),
			Entry("Create with namespace-only key falls back to Kind",
				chaosCall{Op: opCreate, N: 1, Kind: "ConfigMap",
					Key: client.ObjectKey{Namespace: "ns-a"}},
				"chaos: injected Create failure #1 for ConfigMap"),
			Entry("Status().Update with namespaced key",
				chaosCall{Op: opStatusUpdate, N: 4, Kind: "Runner",
					Key: client.ObjectKey{Namespace: "may-system", Name: "r-1"}},
				"chaos: injected Status().Update failure #4 for may-system/r-1"),
		)

		DescribeTable("should build ready-made API errors satisfying only their own apierrors predicate and exact message",
			func(check func()) { check() },
			Entry("chaosConflict", func() {
				errVal := chaosConflict("runners", "runner-1")
				Expect(apierrors.IsConflict(errVal)).Should(BeTrue())
				Expect(apierrors.IsTimeout(errVal)).Should(BeFalse())
				Expect(apierrors.IsForbidden(errVal)).Should(BeFalse())
				Expect(apierrors.IsInvalid(errVal)).Should(BeFalse())
				Expect(errVal.Error()).Should(Equal(
					`Operation cannot be fulfilled on runners.may.konflux-ci.dev "runner-1": ` +
						`the object has been modified; please apply your changes to the latest version and try again`))
				details := statusDetails(errVal)
				Expect(details.Group).Should(Equal("may.konflux-ci.dev"))
				Expect(details.Kind).Should(Equal("runners"))
				Expect(details.Name).Should(Equal("runner-1"))
			}),
			Entry("chaosTimeout", func() {
				errVal := chaosTimeout(opUpdate, "runner-1")
				Expect(apierrors.IsTimeout(errVal)).Should(BeTrue())
				Expect(apierrors.IsServerTimeout(errVal)).Should(BeFalse())
				Expect(apierrors.IsConflict(errVal)).Should(BeFalse())
				Expect(apierrors.IsForbidden(errVal)).Should(BeFalse())
				Expect(apierrors.IsInvalid(errVal)).Should(BeFalse())
				Expect(errVal.Error()).Should(Equal("Timeout: chaos: Update of runner-1 timed out"))
				delay, ok := apierrors.SuggestsClientDelay(errVal)
				Expect(ok).Should(BeTrue())
				Expect(delay).Should(Equal(1))
			}),
			Entry("chaosForbidden", func() {
				errVal := chaosForbidden("runners", "runner-1")
				Expect(apierrors.IsForbidden(errVal)).Should(BeTrue())
				Expect(apierrors.IsConflict(errVal)).Should(BeFalse())
				Expect(apierrors.IsTimeout(errVal)).Should(BeFalse())
				Expect(apierrors.IsInvalid(errVal)).Should(BeFalse())
				Expect(errVal.Error()).Should(Equal(
					`runners.may.konflux-ci.dev "runner-1" is forbidden: chaos: injected denial`))
				details := statusDetails(errVal)
				Expect(details.Group).Should(Equal("may.konflux-ci.dev"))
				Expect(details.Kind).Should(Equal("runners"))
				Expect(details.Name).Should(Equal("runner-1"))
			}),
			Entry("chaosInvalid", func() {
				errVal := chaosInvalid("Runner", "runner-1", "metadata.finalizers",
					"no new finalizers can be added if the object is being deleted")
				Expect(apierrors.IsInvalid(errVal)).Should(BeTrue())
				Expect(apierrors.IsForbidden(errVal)).Should(BeFalse())
				details := statusDetails(errVal)
				Expect(details.Causes).Should(HaveLen(1))
				Expect(details.Causes[0].Type).Should(Equal(metav1.CauseType(field.ErrorTypeForbidden)))
				Expect(details.Causes[0].Field).Should(Equal("metadata.finalizers"))
				Expect(details.Causes[0].Message).Should(Equal(
					"Forbidden: no new finalizers can be added if the object is being deleted"))
				Expect(errVal.Error()).Should(Equal(
					`Runner.may.konflux-ci.dev "runner-1" is invalid: ` +
						`metadata.finalizers: Forbidden: no new finalizers can be added if the object is being deleted`))
			}),
		)
	})

	When("no fault rules or stale mode are configured", func() {
		It("should behave like the stock fake client for Create, Get, List, Update, Patch, Delete, and Status().Update",
			func(ctx SpecContext) {
				By("creating live client and ChaosClient")
				existingPod := newTestPod("pod-1", "ns-a", "node-a", corev1.PodPending)
				live := newChaosTestLive(existingPod)
				chaosInst := newChaosClient(chaosConfig{Live: live, Seed: 7})

				By("creating pod-2, getting it, and listing")
				pod2 := newTestPod("pod-2", "ns-a", "node-b", corev1.PodPending)
				Expect(chaosInst.Create(ctx, pod2)).Should(Succeed())
				fetched := &corev1.Pod{}
				Expect(chaosInst.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-2"}, fetched)).
					Should(Succeed())
				Expect(fetched.Name).Should(Equal("pod-2"))
				podList := &corev1.PodList{}
				Expect(chaosInst.List(ctx, podList)).Should(Succeed())
				Expect(podList.Items).Should(HaveLen(2))
				podList2 := &corev1.PodList{}
				Expect(chaosInst.List(ctx, podList2,
					&client.ListOptions{FieldSelector: fields.OneTermEqualSelector("spec.nodeName", "node-a")})).
					Should(Succeed())
				Expect(podList2.Items).Should(HaveLen(1))
				Expect(podList2.Items[0].Name).Should(Equal("pod-1"))

				By("updating and patching pod-1")
				toUpdate := &corev1.Pod{}
				Expect(chaosInst.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, toUpdate)).
					Should(Succeed())
				setPodLabel(toUpdate, "k", "v1")
				Expect(chaosInst.Update(ctx, toUpdate)).Should(Succeed())
				toPatch := &corev1.Pod{}
				Expect(chaosInst.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, toPatch)).
					Should(Succeed())
				orig := toPatch.DeepCopy()
				setPodLabel(toPatch, "p", "1")
				Expect(chaosInst.Patch(ctx, toPatch, client.MergeFrom(orig))).Should(Succeed())

				By("status updating pod-1")
				toStatus := &corev1.Pod{}
				Expect(chaosInst.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, toStatus)).
					Should(Succeed())
				toStatus.Status.Phase = corev1.PodRunning
				toStatus.Spec.NodeName = "ignored"
				Expect(chaosInst.Status().Update(ctx, toStatus)).Should(Succeed())

				By("deleting pod-2")
				Expect(chaosInst.Delete(ctx, pod2)).Should(Succeed())

				By("calling pass-throughs")
				Expect(chaosInst.Scheme()).Should(Equal(live.Scheme()))
				Expect(chaosInst.RESTMapper()).Should(Equal(live.RESTMapper()))
				gvk, gvkErr := chaosInst.GroupVersionKindFor(&corev1.Pod{})
				Expect(gvkErr).ShouldNot(HaveOccurred())
				Expect(gvk).Should(Equal(corev1.SchemeGroupVersion.WithKind("Pod")))
				namespaced, nsErr := chaosInst.IsObjectNamespaced(&corev1.Pod{})
				Expect(nsErr).ShouldNot(HaveOccurred())
				Expect(namespaced).Should(BeTrue())
				Expect(chaosInst.DeleteAllOf(ctx, &corev1.ConfigMap{}, client.InNamespace("ns-a"))).Should(Succeed())
				Expect(chaosInst.SubResource("status")).ShouldNot(BeNil())

				By("verifying stock-fake errors pass through")
				dupPod := newTestPod("pod-1", "ns-a", "node-a", corev1.PodPending)
				dupErr := chaosInst.Create(ctx, dupPod)
				Expect(apierrors.IsAlreadyExists(dupErr)).Should(BeTrue())
				missingPod := &corev1.Pod{}
				missErr := chaosInst.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "missing-pod"}, missingPod)
				Expect(apierrors.IsNotFound(missErr)).Should(BeTrue())
				Expect(kindOf(live, &unregisteredRuntimeObj{})).Should(Equal("*scheduler.unregisteredRuntimeObj"))

				By("verifying persisted state and call log")
				persisted := &corev1.Pod{}
				Expect(live.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, persisted)).
					Should(Succeed())
				Expect(persisted.Labels).Should(HaveKeyWithValue("k", "v1"))
				Expect(persisted.Labels).Should(HaveKeyWithValue("p", "1"))
				Expect(persisted.Status.Phase).Should(Equal(corev1.PodRunning))
				Expect(persisted.Spec.NodeName).Should(Equal("node-a"))
				checkPod2 := &corev1.Pod{}
				Expect(apierrors.IsNotFound(
					live.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-2"}, checkPod2))).
					Should(BeTrue())

				logEntries := chaosInst.Calls()
				// 13 ops: Create, Get, List, List, Get, Update, Get, Patch,
				// Get, StatusUpdate, Delete, Create(dup fail), Get(missing fail)
				Expect(logEntries).Should(HaveLen(13))
				expected := []struct {
					op       chaosOp
					kind     string
					key      client.ObjectKey
					errCheck func(error) bool
				}{
					{opCreate, "Pod", client.ObjectKey{Namespace: "ns-a", Name: "pod-2"}, nil},
					{opGet, "Pod", client.ObjectKey{Namespace: "ns-a", Name: "pod-2"}, nil},
					{opList, "PodList", client.ObjectKey{}, nil},
					{opList, "PodList", client.ObjectKey{}, nil},
					{opGet, "Pod", client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, nil},
					{opUpdate, "Pod", client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, nil},
					{opGet, "Pod", client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, nil},
					{opPatch, "Pod", client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, nil},
					{opGet, "Pod", client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, nil},
					{opStatusUpdate, "Pod", client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, nil},
					{opDelete, "Pod", client.ObjectKey{Namespace: "ns-a", Name: "pod-2"}, nil},
					{opCreate, "Pod", client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, apierrors.IsAlreadyExists},
					{opGet, "Pod", client.ObjectKey{Namespace: "ns-a", Name: "missing-pod"}, apierrors.IsNotFound},
				}
				for i, want := range expected {
					Expect(logEntries[i].Op).Should(Equal(want.op), "Op mismatch at %d", i)
					Expect(logEntries[i].Kind).Should(Equal(want.kind), "Kind mismatch at %d", i)
					Expect(logEntries[i].Key).Should(Equal(want.key), "Key mismatch at %d", i)
					if want.errCheck == nil {
						Expect(logEntries[i].Err).ShouldNot(HaveOccurred(), "Err mismatch at %d", i)
					} else {
						Expect(want.errCheck(logEntries[i].Err)).Should(BeTrue(), "Err mismatch at %d", i)
					}
				}
			})
	})

	When("a failNth rule is registered", func() {
		It("should fail only the exact Nth call of its operation, persist nothing, and keep per-operation counters isolated",
			func(ctx SpecContext) {
				By("setting up client with failNth rule")
				pod1 := newTestPod("pod-1", "ns-a", "node-a", corev1.PodPending)
				live := newChaosTestLive(pod1)
				chaosInst := newChaosClient(chaosConfig{Live: live, Seed: 7})
				chaosInst.AddRule(failNth(opUpdate, 2))

				By("issuing gets and list")
				for range 2 {
					fetched := &corev1.Pod{}
					Expect(chaosInst.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, fetched)).
						Should(Succeed())
				}
				podList := &corev1.PodList{}
				Expect(chaosInst.List(ctx, podList)).Should(Succeed())

				By("issuing 3 updates")
				for _, step := range []string{"1", "2", "3"} {
					toUpd := &corev1.Pod{}
					Expect(live.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, toUpd)).
						Should(Succeed())
					setPodLabel(toUpd, "step", step)
					errVal := chaosInst.Update(ctx, toUpd)
					if step == "2" {
						Expect(errVal).Should(HaveOccurred())
						Expect(errVal.Error()).Should(Equal("chaos: injected Update failure #2 for ns-a/pod-1"))
						persisted := &corev1.Pod{}
						Expect(live.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, persisted)).
							Should(Succeed())
						Expect(persisted.Labels["step"]).Should(Equal("1"))
					} else {
						Expect(errVal).ShouldNot(HaveOccurred())
					}
				}

				By("issuing status update")
				toStatus := &corev1.Pod{}
				Expect(live.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, toStatus)).
					Should(Succeed())
				toStatus.Status.Phase = corev1.PodRunning
				Expect(chaosInst.Status().Update(ctx, toStatus)).Should(Succeed())

				By("verifying final persisted state")
				final := &corev1.Pod{}
				Expect(live.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, final)).Should(Succeed())
				Expect(final.Labels["step"]).Should(Equal("3"))
			})

		It("should not advance the Nth counter on calls rejected by a predicate", func(ctx SpecContext) {
			By("setting up client with predicate rule")
			otherPod := newTestPod("other", "ns-a", "node-a", corev1.PodPending)
			targetPod := newTestPod("runner-9", "ns-a", "node-a", corev1.PodPending)
			live := newChaosTestLive(otherPod, targetPod)
			chaosInst := newChaosClient(chaosConfig{Live: live, Seed: 7})
			chaosInst.AddRule(failNth(opUpdate, 2).matching(matchName("runner-9")))

			By("issuing 10 updates on other")
			for range 10 {
				toUpd := &corev1.Pod{}
				Expect(live.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "other"}, toUpd)).Should(Succeed())
				setPodLabel(toUpd, "step", "other")
				Expect(chaosInst.Update(ctx, toUpd)).Should(Succeed())
			}

			By("issuing 3 updates on runner-9")
			for idx, step := range []string{"1", "2", "3"} {
				toUpd := &corev1.Pod{}
				Expect(live.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "runner-9"}, toUpd)).Should(Succeed())
				setPodLabel(toUpd, "step", step)
				errVal := chaosInst.Update(ctx, toUpd)
				if idx == 1 {
					Expect(errVal).Should(HaveOccurred())
					Expect(errVal.Error()).Should(Equal("chaos: injected Update failure #12 for ns-a/runner-9"))
					persisted := &corev1.Pod{}
					Expect(live.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "runner-9"}, persisted)).
						Should(Succeed())
					Expect(persisted.Labels["step"]).Should(Equal("1"))
				} else {
					Expect(errVal).ShouldNot(HaveOccurred())
				}
			}
		})
	})

	When("multiple fault rules and custom error builders are registered", func() {
		It("should produce distinct default messages on repeated failures and "+
			"preserve custom apierrors via withError", func(ctx SpecContext) {
			By("registering rules")
			live := newChaosTestLive(newTestPod("pod-1", "ns-a", "node-a", corev1.PodPending))
			chaosInst := newChaosClient(chaosConfig{Live: live})
			chaosInst.AddRule(failMatching(opGet, func(call chaosCall) bool { return call.N <= 2 }))
			chaosInst.AddRule(failNth(opUpdate, 1).withError(chaosConflict("pods", "pod-1")))
			chaosInst.AddRule(failMatching(opUpdate, nil).withError(chaosForbidden("pods", "pod-1")))
			By("checking distinct Get failures")
			for idx, want := range []string{
				"chaos: injected Get failure #1 for ns-a/pod-1",
				"chaos: injected Get failure #2 for ns-a/pod-1",
			} {
				fetched := &corev1.Pod{}
				errVal := chaosInst.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, fetched)
				Expect(errVal).Should(HaveOccurred())
				Expect(errVal.Error()).Should(Equal(want), "Get #%d", idx+1)
			}
			fetched := &corev1.Pod{}
			Expect(chaosInst.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, fetched)).Should(Succeed())
			By("checking first-match-wins Update rules and zero persistence")
			for idx := range 2 {
				toUpd := &corev1.Pod{}
				Expect(live.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, toUpd)).Should(Succeed())
				setPodLabel(toUpd, "k", "v")
				errVal := chaosInst.Update(ctx, toUpd)
				Expect(errVal).Should(HaveOccurred())
				if idx == 0 {
					Expect(apierrors.IsConflict(errVal)).Should(BeTrue())
					Expect(errVal.Error()).Should(ContainSubstring("pod-1"))
					Expect(statusDetails(errVal).Name).Should(Equal("pod-1"))
				} else {
					Expect(apierrors.IsForbidden(errVal)).Should(BeTrue())
				}
			}
			persisted := &corev1.Pod{}
			Expect(live.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, persisted)).Should(Succeed())
			Expect(persisted.Labels).ShouldNot(HaveKey("k"))
		})
	})

	When("a lostAck rule fires on a write", func() {
		DescribeTable("should persist the mutation to live state and still return the configured error",
			func(ctx SpecContext, wantOp chaosOp, run func(SpecContext) (*ChaosClient, error)) {
				chaosInst, errVal := run(ctx)
				Expect(errVal).Should(HaveOccurred())
				calls := chaosInst.Calls()
				Expect(calls).Should(HaveLen(1))
				Expect(calls[0].Op).Should(Equal(wantOp))
				Expect(calls[0].Items).Should(BeZero())
				Expect(calls[0].Err).Should(Equal(errVal))
			},
			Entry("opCreate lostAck", opCreate, func(ctx SpecContext) (*ChaosClient, error) {
				live := newChaosTestLive()
				chaosInst := newChaosClient(chaosConfig{Live: live})
				chaosInst.AddRule(failNth(opCreate, 1).lostAck())
				errVal := chaosInst.Create(ctx, newTestPod("pod-new", "ns-a", "node-a", corev1.PodPending))
				Expect(errVal).Should(MatchError("chaos: injected Create failure #1 for ns-a/pod-new"))
				fetched := &corev1.Pod{}
				Expect(live.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-new"}, fetched)).Should(Succeed())
				return chaosInst, errVal
			}),
			Entry("opUpdate lostAck", opUpdate, func(ctx SpecContext) (*ChaosClient, error) {
				live := newChaosTestLive(newTestPod("pod-1", "ns-a", "node-a", corev1.PodPending))
				chaosInst := newChaosClient(chaosConfig{Live: live})
				chaosInst.AddRule(failNth(opUpdate, 1).withError(chaosTimeout(opUpdate, "pod-1")).lostAck())
				toUpd := &corev1.Pod{}
				Expect(live.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, toUpd)).Should(Succeed())
				setPodLabel(toUpd, "k", "written")
				errVal := chaosInst.Update(ctx, toUpd)
				Expect(apierrors.IsTimeout(errVal)).Should(BeTrue())
				Expect(errVal).Should(MatchError("Timeout: chaos: Update of pod-1 timed out"))
				fetched := &corev1.Pod{}
				Expect(live.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, fetched)).Should(Succeed())
				Expect(fetched.Labels).Should(HaveKeyWithValue("k", "written"))
				return chaosInst, errVal
			}),
			Entry("opPatch lostAck", opPatch, func(ctx SpecContext) (*ChaosClient, error) {
				live := newChaosTestLive(newTestPod("pod-1", "ns-a", "node-a", corev1.PodPending))
				chaosInst := newChaosClient(chaosConfig{Live: live})
				chaosInst.AddRule(failNth(opPatch, 1).lostAck())
				fetched := &corev1.Pod{}
				Expect(live.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, fetched)).Should(Succeed())
				orig := fetched.DeepCopy()
				setPodLabel(fetched, "p", "patched")
				errVal := chaosInst.Patch(ctx, fetched, client.MergeFrom(orig))
				Expect(errVal).Should(MatchError("chaos: injected Patch failure #1 for ns-a/pod-1"))
				check := &corev1.Pod{}
				Expect(live.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, check)).Should(Succeed())
				Expect(check.Labels).Should(HaveKeyWithValue("p", "patched"))
				return chaosInst, errVal
			}),
			Entry("opDelete lostAck", opDelete, func(ctx SpecContext) (*ChaosClient, error) {
				podDel := newTestPod("pod-del", "ns-a", "node-a", corev1.PodPending)
				live := newChaosTestLive(podDel)
				chaosInst := newChaosClient(chaosConfig{Live: live})
				chaosInst.AddRule(failNth(opDelete, 1).lostAck())
				errVal := chaosInst.Delete(ctx, podDel)
				Expect(errVal).Should(MatchError("chaos: injected Delete failure #1 for ns-a/pod-del"))
				miss := &corev1.Pod{}
				Expect(apierrors.IsNotFound(live.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-del"}, miss))).
					Should(BeTrue())
				return chaosInst, errVal
			}),
			Entry("opStatusUpdate lostAck", opStatusUpdate, func(ctx SpecContext) (*ChaosClient, error) {
				live := newChaosTestLive(newTestPod("pod-1", "ns-a", "node-a", corev1.PodPending))
				chaosInst := newChaosClient(chaosConfig{Live: live})
				chaosInst.AddRule(failNth(opStatusUpdate, 1).withError(chaosTimeout(opStatusUpdate, "pod-1")).lostAck())
				toStatus := &corev1.Pod{}
				Expect(live.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, toStatus)).Should(Succeed())
				toStatus.Status.Phase = corev1.PodRunning
				errVal := chaosInst.Status().Update(ctx, toStatus)
				Expect(apierrors.IsTimeout(errVal)).Should(BeTrue())
				Expect(errVal).Should(MatchError("Timeout: chaos: Status().Update of pod-1 timed out"))
				check := &corev1.Pod{}
				Expect(live.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, check)).Should(Succeed())
				Expect(check.Status.Phase).Should(Equal(corev1.PodRunning))
				return chaosInst, errVal
			}),
		)

		It("should surface the real live error when a lostAck write itself fails on live", func(ctx SpecContext) {
			live := newChaosTestLive(newTestPod("pod-1", "ns-a", "node-a", corev1.PodPending))
			stale := &corev1.Pod{}
			Expect(live.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, stale)).Should(Succeed())
			bump := &corev1.Pod{}
			Expect(live.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, bump)).Should(Succeed())
			setPodLabel(bump, "bump", "1")
			Expect(live.Update(ctx, bump)).Should(Succeed())
			chaosInst := newChaosClient(chaosConfig{Live: live})
			chaosInst.AddRule(failNth(opUpdate, 1).withError(chaosTimeout(opUpdate, "pod-1")).lostAck())
			setPodLabel(stale, "k", "v")
			errVal := chaosInst.Update(ctx, stale)
			Expect(apierrors.IsConflict(errVal)).Should(BeTrue())
			Expect(apierrors.IsTimeout(errVal)).Should(BeFalse())
		})
	})

	When("a probabilistic fault rule is registered", func() {
		It("should never fault at p=0, always fault at p=1, and "+
			"reproduce identical sequences from the same seed", func(ctx SpecContext) {
			By("p=0 never faults")
			live := newChaosTestLive(newTestPod("pod-1", "ns-a", "node-a", corev1.PodPending))
			cc0 := newChaosClient(chaosConfig{Live: live})
			cc0.AddRule(failWithProbability(opGet, 0))
			for range 50 {
				fetched := &corev1.Pod{}
				Expect(cc0.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, fetched)).Should(Succeed())
			}
			By("p=1 always faults with exact #1..#50 messages")
			cc1 := newChaosClient(chaosConfig{Live: live})
			cc1.AddRule(failWithProbability(opGet, 1))
			for idx := range 50 {
				fetched := &corev1.Pod{}
				errVal := cc1.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, fetched)
				Expect(errVal).Should(HaveOccurred())
				Expect(errVal.Error()).Should(Equal(
					fmt.Sprintf("chaos: injected Get failure #%d for ns-a/pod-1", idx+1)))
			}
			By("p=0.5 seeded reproducibility")
			runMask := func() []bool {
				c := newChaosClient(chaosConfig{Live: live, Seed: 123})
				c.AddRule(failWithProbability(opGet, 0.5))
				mask := make([]bool, 40)
				for idx := range mask {
					fetched := &corev1.Pod{}
					mask[idx] = c.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, fetched) != nil
				}
				return mask
			}
			m1 := runMask()
			m2 := runMask()
			Expect(m1).Should(Equal(m2))
			Expect(m1).Should(ContainElement(true))
			Expect(m1).Should(ContainElement(false))
		})
	})

	When("stale reads are enabled", func() {
		It("should serve reads and field-selected lists from the snapshot "+
			"until Sync while routing writes to live", func(ctx SpecContext) {
			By("verifying live reads before stale mode")
			live := newChaosTestLive(newTestPod("pod-1", "ns-a", "node-a", corev1.PodPending))
			chaosInst := newChaosClient(chaosConfig{
				Live: live, NewTwin: newChaosTestTwinFactory(),
				Mirror: []client.ObjectList{&corev1.PodList{}},
			})
			Expect(chaosInst.Sync(ctx)).Should(Succeed())
			toUpd := &corev1.Pod{}
			Expect(live.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, toUpd)).Should(Succeed())
			toUpd.Spec.NodeName = "node-b"
			Expect(live.Update(ctx, toUpd)).Should(Succeed())
			fetched := &corev1.Pod{}
			Expect(chaosInst.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, fetched)).Should(Succeed())
			Expect(fetched.Spec.NodeName).Should(Equal("node-b"))
			By("writing to live while stale mode serves snapshot")
			chaosInst.SetStaleReads(true)
			Expect(chaosInst.Sync(ctx)).Should(Succeed())
			fetched2 := &corev1.Pod{}
			Expect(live.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, fetched2)).Should(Succeed())
			fetched2.Spec.NodeName = "node-c"
			Expect(chaosInst.Update(ctx, fetched2)).Should(Succeed())
			pod2 := newTestPod("pod-2", "ns-a", "node-c", corev1.PodPending)
			Expect(chaosInst.Create(ctx, pod2)).Should(Succeed())
			checkLive := &corev1.Pod{}
			Expect(live.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, checkLive)).Should(Succeed())
			Expect(checkLive.Spec.NodeName).Should(Equal("node-c"))
			checkLive2 := &corev1.Pod{}
			Expect(live.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-2"}, checkLive2)).Should(Succeed())
			stalePod := &corev1.Pod{}
			Expect(chaosInst.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, stalePod)).Should(Succeed())
			Expect(stalePod.Spec.NodeName).Should(Equal("node-b"))
			missPod := &corev1.Pod{}
			Expect(apierrors.IsNotFound(chaosInst.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-2"}, missPod))).
				Should(BeTrue())
			podList := &corev1.PodList{}
			Expect(chaosInst.List(ctx, podList)).Should(Succeed())
			Expect(podList.Items).Should(HaveLen(1))
			Expect(podList.Items[0].Name).Should(Equal("pod-1"))
			filtered := &corev1.PodList{}
			Expect(chaosInst.List(ctx, filtered, &client.ListOptions{
				FieldSelector: fields.OneTermEqualSelector("spec.nodeName", "node-b"),
			})).Should(Succeed())
			Expect(filtered.Items).Should(HaveLen(1))
			Expect(filtered.Items[0].Name).Should(Equal("pod-1"))
			filtered2 := &corev1.PodList{}
			Expect(chaosInst.List(ctx, filtered2, &client.ListOptions{
				FieldSelector: fields.OneTermEqualSelector("spec.nodeName", "node-c"),
			})).Should(Succeed())
			Expect(filtered2.Items).Should(BeEmpty())
			By("verifying stale RV Conflict")
			setPodLabel(stalePod, "x", "1")
			Expect(apierrors.IsConflict(chaosInst.Update(ctx, stalePod))).Should(BeTrue())
			By("syncing snapshot and verifying updated reads")
			Expect(chaosInst.Sync(ctx)).Should(Succeed())
			afterPod := &corev1.Pod{}
			Expect(chaosInst.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, afterPod)).Should(Succeed())
			Expect(afterPod.Spec.NodeName).Should(Equal("node-c"))
			afterList := &corev1.PodList{}
			Expect(chaosInst.List(ctx, afterList)).Should(Succeed())
			Expect(afterList.Items).Should(HaveLen(2))
			Expect([]string{afterList.Items[0].Name, afterList.Items[1].Name}).
				Should(ConsistOf("pod-1", "pod-2"))
			afterFiltered := &corev1.PodList{}
			Expect(chaosInst.List(ctx, afterFiltered, &client.ListOptions{
				FieldSelector: fields.OneTermEqualSelector("spec.nodeName", "node-c"),
			})).Should(Succeed())
			Expect(afterFiltered.Items).Should(HaveLen(2))
			Expect([]string{afterFiltered.Items[0].Name, afterFiltered.Items[1].Name}).
				Should(ConsistOf("pod-1", "pod-2"))
		})

		DescribeTable("should handle Sync with nothing to mirror or missing twin factory without panicking",
			func(ctx SpecContext, body func(SpecContext)) {
				body(ctx)
			},
			Entry("NewTwin nil falls back to live", func(ctx SpecContext) {
				live := newChaosTestLive(newTestPod("pod-1", "ns-a", "node-a", corev1.PodPending))
				chaosInst := newChaosClient(chaosConfig{Live: live})
				chaosInst.SetStaleReads(true)
				Expect(chaosInst.Sync(ctx)).Should(MatchError("chaos client: Sync needs a twin factory"))
				miss := &corev1.Pod{}
				Expect(chaosInst.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, miss)).Should(Succeed())
				pl := &corev1.PodList{}
				Expect(chaosInst.List(ctx, pl)).Should(Succeed())
				Expect(pl.Items).Should(HaveLen(1))
			}),
			Entry("Mirror nil creates empty snapshot", func(ctx SpecContext) {
				live := newChaosTestLive(newTestPod("pod-1", "ns-a", "node-a", corev1.PodPending))
				chaosInst := newChaosClient(chaosConfig{
					Live: live, NewTwin: newChaosTestTwinFactory(),
				})
				Expect(chaosInst.Sync(ctx)).Should(Succeed())
				chaosInst.SetStaleReads(true)
				miss := &corev1.Pod{}
				Expect(apierrors.IsNotFound(chaosInst.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, miss))).
					Should(BeTrue())
				pl := &corev1.PodList{}
				Expect(chaosInst.List(ctx, pl)).Should(Succeed())
				Expect(pl.Items).Should(BeEmpty())
			}),
			Entry("Mirror empty slice creates empty snapshot", func(ctx SpecContext) {
				live := newChaosTestLive(newTestPod("pod-1", "ns-a", "node-a", corev1.PodPending))
				chaosInst := newChaosClient(chaosConfig{
					Live: live, NewTwin: newChaosTestTwinFactory(),
					Mirror: []client.ObjectList{},
				})
				Expect(chaosInst.Sync(ctx)).Should(Succeed())
				chaosInst.SetStaleReads(true)
				miss := &corev1.Pod{}
				Expect(apierrors.IsNotFound(chaosInst.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, miss))).
					Should(BeTrue())
				pl := &corev1.PodList{}
				Expect(chaosInst.List(ctx, pl)).Should(Succeed())
				Expect(pl.Items).Should(BeEmpty())
			}),
			Entry("empty live store creates empty snapshot", func(ctx SpecContext) {
				live := newChaosTestLive()
				chaosInst := newChaosClient(chaosConfig{
					Live: live, NewTwin: newChaosTestTwinFactory(),
					Mirror: []client.ObjectList{&corev1.PodList{}},
				})
				Expect(chaosInst.Sync(ctx)).Should(Succeed())
				Expect(live.Create(ctx, newTestPod("pod-1", "ns-a", "node-a", corev1.PodPending))).Should(Succeed())
				chaosInst.SetStaleReads(true)
				miss := &corev1.Pod{}
				Expect(apierrors.IsNotFound(chaosInst.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, miss))).
					Should(BeTrue())
				check := &corev1.Pod{}
				Expect(live.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, check)).Should(Succeed())
			}),
		)
	})

	When("configuring list ordering and recording List item counts in the call log", func() {
		DescribeTable("should handle degenerate 0- and 1-item lists under all three orders",
			func(ctx SpecContext, count int, order chaosOrder) {
				var pods []client.Object
				if count == 1 {
					pods = []client.Object{newTestPod("pod-1", "ns-a", "node-a", corev1.PodPending)}
				}
				live := newChaosTestLive(pods...)
				cc := newChaosClient(chaosConfig{Live: live, Seed: 7})
				cc.SetListOrder(order)
				pl := &corev1.PodList{}
				Expect(cc.List(ctx, pl)).Should(Succeed())
				if count == 0 {
					Expect(pl.Items).Should(BeEmpty())
				} else {
					Expect(pl.Items).Should(HaveLen(1))
					Expect(pl.Items[0].Name).Should(Equal("pod-1"))
				}
				calls := cc.Calls()
				Expect(calls).Should(HaveLen(1))
				Expect(calls[0].Items).Should(Equal(count))
				Expect(calls[0].Err).ShouldNot(HaveOccurred())
				n, err := reorderList(&corev1.PodList{}, orderShuffled, nil)
				Expect(err).ShouldNot(HaveOccurred())
				Expect(n).Should(Equal(0))
			},
			Entry("0 items as stored", 0, orderAsStored),
			Entry("1 item as stored", 1, orderAsStored),
			Entry("0 items reversed", 0, orderReversed),
			Entry("1 item reversed", 1, orderReversed),
			Entry("0 items shuffled", 0, orderShuffled),
			Entry("1 item shuffled", 1, orderShuffled),
		)

		It("should order 5 items deterministically as stored, reversed, and shuffled across seeds 1 to 20",
			func(ctx SpecContext) {
				By("preparing 5-pod fixtures and expected orderings")
				pods := newFiveTestPods()
				asStored := []string{"pod-1", "pod-2", "pod-3", "pod-4", "pod-5"}
				reversed := []string{"pod-5", "pod-4", "pod-3", "pod-2", "pod-1"}

				By("verifying as-stored order")
				live1 := newChaosTestLive(pods...)
				cc1 := newChaosClient(chaosConfig{Live: live1, Seed: 7})
				cc1.SetListOrder(orderAsStored)
				pl := &corev1.PodList{}
				Expect(cc1.List(ctx, pl)).Should(Succeed())
				Expect(podNames(pl)).Should(Equal(asStored))

				By("verifying reversed order")
				live2 := newChaosTestLive(pods...)
				cc2 := newChaosClient(chaosConfig{Live: live2, Seed: 7})
				cc2.SetListOrder(orderReversed)
				pl2 := &corev1.PodList{}
				Expect(cc2.List(ctx, pl2)).Should(Succeed())
				Expect(podNames(pl2)).Should(Equal(reversed))

				By("verifying shuffled diversity and stream independence")
				seenOrders := map[string]bool{}
				for seed := int64(1); seed <= 20; seed++ {
					lv := newChaosTestLive(pods...)
					cc := newChaosClient(chaosConfig{Live: lv, Seed: seed})
					cc.SetListOrder(orderShuffled)
					pl3 := &corev1.PodList{}
					Expect(cc.List(ctx, pl3)).Should(Succeed())
					Expect(pl3.Items).Should(HaveLen(5))
					gotNames := podNames(pl3)
					Expect(gotNames).Should(ConsistOf(asStored))
					seenOrders[strings.Join(gotNames, ",")] = true
				}
				Expect(len(seenOrders)).Should(BeNumerically(">=", 2))

				liveA := newChaosTestLive(pods...)
				liveB := newChaosTestLive(pods...)
				ccA := newChaosClient(chaosConfig{Live: liveA, Seed: 42})
				ccB := newChaosClient(chaosConfig{Live: liveB, Seed: 42})
				ccA.SetListOrder(orderShuffled)
				ccB.SetListOrder(orderShuffled)
				ccB.AddRule(failWithProbability(opGet, 0.5))
				var ordersA, ordersB [][]string
				for i := 0; i < 3; i++ {
					pla := &corev1.PodList{}
					plb := &corev1.PodList{}
					Expect(ccA.List(ctx, pla)).Should(Succeed())
					Expect(ccB.List(ctx, plb)).Should(Succeed())
					for k := 0; k < 10; k++ {
						f := &corev1.Pod{}
						_ = ccB.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, f)
					}
					ordersA = append(ordersA, podNames(pla))
					ordersB = append(ordersB, podNames(plb))
				}
				Expect(ordersA).Should(Equal(ordersB))
			})

		It("should record exact item counts and field selectors in Calls() across orders and empty matches",
			func(ctx SpecContext) {
				By("seeding live with 5 pods and exercising all order/selector combinations")
				pods := newFiveTestPods()
				live := newChaosTestLive(pods...)
				cc := newChaosClient(chaosConfig{Live: live, Seed: 7})

				cc.SetListOrder(orderAsStored)
				Expect(cc.List(ctx, &corev1.PodList{})).Should(Succeed())
				cc.SetListOrder(orderReversed)
				Expect(cc.List(ctx, &corev1.PodList{})).Should(Succeed())
				cc.SetListOrder(orderShuffled)
				Expect(cc.List(ctx, &corev1.PodList{})).Should(Succeed())
				Expect(cc.List(ctx, &corev1.PodList{},
					&client.ListOptions{
						FieldSelector: fields.OneTermEqualSelector("spec.nodeName", "node-a"),
					})).Should(Succeed())
				Expect(cc.List(ctx, &corev1.PodList{},
					&client.ListOptions{
						FieldSelector: fields.OneTermEqualSelector("spec.nodeName", "node-missing"),
					})).Should(Succeed())

				By("asserting call log entries and snapshot isolation")
				calls := cc.Calls()
				Expect(calls).Should(HaveLen(5))
				Expect(calls[0].Op).Should(Equal(opList))
				Expect(calls[0].Kind).Should(Equal("PodList"))
				Expect(calls[0].Selector).Should(BeEmpty())
				Expect(calls[0].Items).Should(Equal(5))
				Expect(calls[0].Err).ShouldNot(HaveOccurred())
				Expect(calls[1].Items).Should(Equal(5))
				Expect(calls[2].Items).Should(Equal(5))
				Expect(calls[3].Selector).Should(Equal("spec.nodeName=node-a"))
				Expect(calls[3].Items).Should(Equal(3))
				Expect(calls[4].Selector).Should(Equal("spec.nodeName=node-missing"))
				Expect(calls[4].Items).Should(BeZero())
				Expect(calls[4].Err).ShouldNot(HaveOccurred())

				snap := cc.Calls()
				snap[0].Items = 999
				Expect(cc.Calls()[0].Items).Should(Equal(5))
			})
	})

	When("a context is canceled before a ChaosClient call", func() {
		DescribeTable("should fail with context.Canceled, record the call, consume no rule or hook, and cause no side effect",
			func(ctx SpecContext, op chaosOp) {
				live := newChaosTestLive(newTestPod("pod-1", "ns-a", "node-a", corev1.PodPending))
				cc := newChaosClient(chaosConfig{Live: live, Seed: 7})
				var hookFired bool
				if op == opUpdate {
					cc.AddHook(beforeNth(opUpdate, 1, func(call chaosCall) { hookFired = true }))
					cc.AddRule(failNth(opUpdate, 1))
				}
				canceledCtx, cancel := context.WithCancel(ctx)
				cancel()

				var errVal error
				switch op {
				case opGet:
					errVal = cc.Get(canceledCtx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, &corev1.Pod{})
				case opList:
					errVal = cc.List(canceledCtx, &corev1.PodList{})
				case opCreate:
					errVal = cc.Create(canceledCtx, newTestPod("pod-2", "ns-a", "node-a", corev1.PodPending))
				case opUpdate:
					toUpd := &corev1.Pod{}
					Expect(live.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, toUpd)).Should(Succeed())
					setPodLabel(toUpd, "v", "mutated")
					errVal = cc.Update(canceledCtx, toUpd)
				case opPatch:
					fetched := &corev1.Pod{}
					Expect(live.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, fetched)).Should(Succeed())
					orig := fetched.DeepCopy()
					setPodLabel(fetched, "p", "1")
					errVal = cc.Patch(canceledCtx, fetched, client.MergeFrom(orig))
				case opDelete:
					errVal = cc.Delete(canceledCtx, newTestPod("pod-1", "ns-a", "node-a", corev1.PodPending))
				case opStatusUpdate:
					toStatus := &corev1.Pod{}
					Expect(live.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, toStatus)).Should(Succeed())
					toStatus.Status.Phase = corev1.PodRunning
					errVal = cc.Status().Update(canceledCtx, toStatus)
				}
				Expect(errVal).Should(HaveOccurred())
				Expect(errors.Is(errVal, context.Canceled)).Should(BeTrue())
				// Assert no live side effect for any write op path.
				Expect(apierrors.IsNotFound(live.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-2"}, &corev1.Pod{}))).
					Should(BeTrue())
				check := &corev1.Pod{}
				Expect(live.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, check)).Should(Succeed())
				Expect(check.Labels).ShouldNot(HaveKey("v"))
				Expect(check.Labels).ShouldNot(HaveKey("p"))
				Expect(check.Status.Phase).Should(Equal(corev1.PodPending))
				calls := cc.Calls()
				Expect(calls).Should(HaveLen(1))
				Expect(calls[0].Op).Should(Equal(op))
				Expect(errors.Is(calls[0].Err, context.Canceled)).Should(BeTrue())
				if op == opUpdate {
					Expect(hookFired).Should(BeFalse())
					toUpd2 := &corev1.Pod{}
					Expect(live.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, toUpd2)).Should(Succeed())
					setPodLabel(toUpd2, "v", "mutated")
					err2 := cc.Update(ctx, toUpd2)
					Expect(err2).Should(MatchError("chaos: injected Update failure #1 for ns-a/pod-1"))
					Expect(hookFired).Should(BeTrue())
				}
			},
			Entry("opGet", opGet),
			Entry("opList", opList),
			Entry("opCreate", opCreate),
			Entry("opUpdate", opUpdate),
			Entry("opPatch", opPatch),
			Entry("opDelete", opDelete),
			Entry("opStatusUpdate", opStatusUpdate),
		)

		It("should also fail before side effects when context deadline is already exceeded",
			func(ctx SpecContext) {
				live := newChaosTestLive(newTestPod("pod-1", "ns-a", "node-a", corev1.PodPending))
				cc := newChaosClient(chaosConfig{Live: live, Seed: 7})
				expiredCtx, cancel := context.WithDeadline(ctx, time.Now().Add(-time.Second))
				defer cancel()
				toUpd := &corev1.Pod{}
				Expect(live.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, toUpd)).Should(Succeed())
				setPodLabel(toUpd, "v", "mutated")
				errVal := cc.Update(expiredCtx, toUpd)
				Expect(errors.Is(errVal, context.DeadlineExceeded)).Should(BeTrue())
				check := &corev1.Pod{}
				Expect(live.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, check)).Should(Succeed())
				Expect(check.Labels).ShouldNot(HaveKey("v"))
			})
	})

	When("a hook cancels the context", func() {
		type beforeHookCancelCase struct {
			op    chaosOp
			hookN int
			// call issues every call up to and including the hooked one and returns the hooked call's error.
			call func(ctx, reqCtx context.Context, cc *ChaosClient, live client.Client) error
			// assertNoSideEffect checks the hooked call left the live state as it was before it.
			assertNoSideEffect func(ctx context.Context, live client.Client)
		}
		DescribeTable(
			"should fail with context.Canceled, record 0 items, and cause no side effect "+
				"when a before-hook cancels the context",
			func(ctx SpecContext, tc beforeHookCancelCase) {
				live := newChaosTestLive(newTestPod("pod-1", "ns-a", "node-a", corev1.PodPending))
				cc := newChaosClient(chaosConfig{Live: live, Seed: 7})
				reqCtx, cancel := context.WithCancel(ctx)
				defer cancel()
				cc.AddHook(beforeNth(tc.op, tc.hookN, func(chaosCall) { cancel() }))

				errVal := tc.call(ctx, reqCtx, cc, live)

				Expect(errors.Is(errVal, context.Canceled)).Should(BeTrue())
				calls := cc.Calls()
				Expect(calls).Should(HaveLen(tc.hookN))
				hooked := calls[tc.hookN-1]
				Expect(hooked.Op).Should(Equal(tc.op))
				Expect(hooked.Items).Should(BeZero())
				Expect(errors.Is(hooked.Err, context.Canceled)).Should(BeTrue())
				tc.assertNoSideEffect(ctx, live)
			},
			Entry("Update", beforeHookCancelCase{
				op:    opUpdate,
				hookN: 2,
				call: func(ctx, reqCtx context.Context, cc *ChaosClient, live client.Client) error {
					first := &corev1.Pod{}
					Expect(live.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, first)).Should(Succeed())
					setPodLabel(first, "step", "1")
					Expect(cc.Update(reqCtx, first)).Should(Succeed())
					second := &corev1.Pod{}
					Expect(live.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, second)).Should(Succeed())
					setPodLabel(second, "step", "2")
					return cc.Update(reqCtx, second)
				},
				assertNoSideEffect: func(ctx context.Context, live client.Client) {
					check := &corev1.Pod{}
					Expect(live.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, check)).Should(Succeed())
					Expect(check.Labels["step"]).Should(Equal("1"))
				},
			}),
			Entry("Create", beforeHookCancelCase{
				op:    opCreate,
				hookN: 1,
				call: func(_, reqCtx context.Context, cc *ChaosClient, _ client.Client) error {
					return cc.Create(reqCtx, newTestPod("pod-new", "ns-a", "node-a", corev1.PodPending))
				},
				assertNoSideEffect: func(ctx context.Context, live client.Client) {
					Expect(apierrors.IsNotFound(
						live.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-new"}, &corev1.Pod{}),
					)).Should(BeTrue())
				},
			}),
		)

		It("should not undo the write when an after-hook cancels the context", func(ctx SpecContext) {
			live := newChaosTestLive(newTestPod("pod-1", "ns-a", "node-a", corev1.PodPending))
			cc := newChaosClient(chaosConfig{Live: live, Seed: 7})
			reqCtx, cancel := context.WithCancel(ctx)
			defer cancel()
			cc.AddHook(afterNth(opUpdate, 1, func(chaosCall) { cancel() }))
			toUpd := &corev1.Pod{}
			Expect(live.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, toUpd)).Should(Succeed())
			setPodLabel(toUpd, "v", "persisted")
			err := cc.Update(reqCtx, toUpd)
			Expect(err).ShouldNot(HaveOccurred())
			Expect(errors.Is(reqCtx.Err(), context.Canceled)).Should(BeTrue())
			calls := cc.Calls()
			Expect(calls).Should(HaveLen(1))
			Expect(calls[0].Op).Should(Equal(opUpdate))
			Expect(calls[0].Items).Should(BeZero())
			Expect(calls[0].Err).ShouldNot(HaveOccurred())
			check := &corev1.Pod{}
			Expect(live.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, check)).Should(Succeed())
			Expect(check.Labels["v"]).Should(Equal("persisted"))
		})
	})

	When("beforeNth and afterNth hooks are registered", func() {
		It("should run hooks around the exact Nth call without holding internal locks so re-entrant calls succeed",
			func(ctx SpecContext) {
				By("registering before/after hooks that perform re-entrant reads")
				live := newChaosTestLive(newTestPod("pod-1", "ns-a", "node-a", corev1.PodPending))
				cc := newChaosClient(chaosConfig{Live: live, Seed: 7})
				type seen struct {
					Op  chaosOp
					N   int
					Key client.ObjectKey
				}
				var beforeCalls []seen
				var afterCalls []seen
				var beforeSaw string
				var afterSaw string
				cc.AddHook(beforeNth(opUpdate, 1, func(call chaosCall) {
					beforeCalls = append(beforeCalls, seen{Op: call.Op, N: call.N, Key: call.Key})
					f := &corev1.Pod{}
					Expect(cc.Get(ctx, call.Key, f)).Should(Succeed())
					_ = cc.Calls()
					if f.Labels != nil {
						beforeSaw = f.Labels["k"]
					}
				}))
				cc.AddHook(afterNth(opUpdate, 1, func(call chaosCall) {
					afterCalls = append(afterCalls, seen{Op: call.Op, N: call.N, Key: call.Key})
					f := &corev1.Pod{}
					Expect(cc.Get(ctx, call.Key, f)).Should(Succeed())
					_ = cc.Calls()
					if f.Labels != nil {
						afterSaw = f.Labels["k"]
					}
				}))

				By("executing the hooked Update via goroutine and asserting hook observations")
				done := make(chan error, 1)
				go func() {
					defer GinkgoRecover()
					toUpd := &corev1.Pod{}
					if err := live.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, toUpd); err != nil {
						done <- err
						return
					}
					setPodLabel(toUpd, "k", "updated")
					done <- cc.Update(ctx, toUpd)
				}()
				select {
				case err := <-done:
					Expect(err).ShouldNot(HaveOccurred())
				case <-ctx.Done():
					Fail("deadlocked")
				}
				Expect(beforeCalls).Should(HaveLen(1))
				Expect(beforeCalls[0].Op).Should(Equal(opUpdate))
				Expect(beforeCalls[0].N).Should(Equal(1))
				Expect(beforeCalls[0].Key).Should(Equal(client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}))
				Expect(beforeSaw).Should(BeEmpty())
				Expect(afterCalls).Should(HaveLen(1))
				Expect(afterCalls[0].Op).Should(Equal(opUpdate))
				Expect(afterCalls[0].N).Should(Equal(1))
				Expect(afterCalls[0].Key).Should(Equal(client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}))
				Expect(afterSaw).Should(Equal("updated"))

				By("verifying N==1 hooks do not fire on second Update")
				toUpd2 := &corev1.Pod{}
				Expect(live.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, toUpd2)).Should(Succeed())
				setPodLabel(toUpd2, "k", "second")
				Expect(cc.Update(ctx, toUpd2)).Should(Succeed())
				Expect(beforeCalls).Should(HaveLen(1))
				Expect(afterCalls).Should(HaveLen(1))
			}, SpecTimeout(2*time.Second))

		It("should pass zero ObjectKey on opList hooks and exact ObjectKey on opStatusUpdate hooks",
			func(ctx SpecContext) {
				live := newChaosTestLive(newTestPod("pod-1", "ns-a", "node-a", corev1.PodPending))
				cc := newChaosClient(chaosConfig{Live: live, Seed: 7})
				var listKey client.ObjectKey
				listHookFired := false
				cc.AddHook(beforeNth(opList, 1, func(call chaosCall) {
					listHookFired = true
					listKey = call.Key
				}))
				Expect(cc.List(ctx, &corev1.PodList{})).Should(Succeed())
				Expect(listHookFired).Should(BeTrue())
				Expect(listKey).Should(Equal(client.ObjectKey{}))

				live2 := newChaosTestLive(newTestPod("pod-1", "ns-a", "node-a", corev1.PodPending))
				cc2 := newChaosClient(chaosConfig{Live: live2, Seed: 7})
				var statusKey client.ObjectKey
				cc2.AddHook(beforeNth(opStatusUpdate, 1, func(call chaosCall) { statusKey = call.Key }))
				toStatus := &corev1.Pod{}
				Expect(live2.Get(ctx, client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}, toStatus)).Should(Succeed())
				toStatus.Status.Phase = corev1.PodRunning
				Expect(cc2.Status().Update(ctx, toStatus)).Should(Succeed())
				Expect(statusKey).Should(Equal(client.ObjectKey{Namespace: "ns-a", Name: "pod-1"}))
			})
	})

	When("50 goroutines mix every ChaosClient operation concurrently", func() {
		It("should complete without data races or panics", Label("race"), func(ctx SpecContext) {
			By("seeding live and configuring initial chaos fault and hook")
			pods := make([]client.Object, 20)
			for i := range 20 {
				pods[i] = newTestPod(
					fmt.Sprintf("pod-%d", i+1), "ns-a", "node-a", corev1.PodPending)
			}
			live := newChaosTestLive(pods...)
			cc := newChaosClient(chaosConfig{
				Live: live, NewTwin: newChaosTestTwinFactory(),
				Mirror: []client.ObjectList{&corev1.PodList{}}, Seed: 99,
			})
			Expect(cc.Sync(ctx)).Should(Succeed())
			cc.AddRule(failWithProbability(opGet, 0.1))
			cc.AddHook(beforeNth(opList, 1, func(call chaosCall) { _ = cc.Calls() }))

			By("launching 50 goroutines mixing all operations")
			start := make(chan struct{})
			var wg sync.WaitGroup
			for g := 0; g < 50; g++ {
				wg.Add(1)
				gn := g
				go func() {
					defer wg.Done()
					defer GinkgoRecover()
					<-start
					cc.AddRule(failWithProbability(opGet, 0.01))
					cc.AddHook(afterNth(opGet, 9999, func(chaosCall) {}))
					for iter := range 20 {
						if ctx.Err() != nil {
							return
						}
						name := fmt.Sprintf("pod-%d", (gn+iter)%30+1)
						key := client.ObjectKey{Namespace: "ns-a", Name: name}
						_ = cc.Get(ctx, key, &corev1.Pod{})
						_ = cc.List(ctx, &corev1.PodList{})
						_ = cc.Create(ctx, newTestPod(name+"-new", "ns-a", "node-a", corev1.PodPending))
						toUpd := &corev1.Pod{}
						if live.Get(ctx, key, toUpd) == nil {
							setPodLabel(toUpd, "x", "1")
							_ = cc.Update(ctx, toUpd)
						}
						fetched := &corev1.Pod{}
						if live.Get(ctx, key, fetched) == nil {
							orig := fetched.DeepCopy()
							setPodLabel(fetched, "p", "1")
							_ = cc.Patch(ctx, fetched, client.MergeFrom(orig))
						}
						_ = cc.Delete(ctx, newTestPod(name, "ns-a", "node-a", corev1.PodPending))
						toStatus := &corev1.Pod{}
						if live.Get(ctx, key, toStatus) == nil {
							toStatus.Status.Phase = corev1.PodRunning
							_ = cc.Status().Update(ctx, toStatus)
						}
						cc.SetListOrder(orderShuffled)
						cc.SetStaleReads(iter%2 == 0)
						_ = cc.Sync(ctx)
						_ = cc.Calls()
					}
				}()
			}
			close(start)
			done := make(chan struct{})
			go func() { wg.Wait(); close(done) }()
			select {
			case <-done:
			case <-ctx.Done():
				Fail("timed out")
			}
			Expect(cc.Calls()).ShouldNot(BeEmpty())
		}, SpecTimeout(15*time.Second))
	})
})
