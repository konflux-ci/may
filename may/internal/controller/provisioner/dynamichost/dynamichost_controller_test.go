/*
Copyright 2025.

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

package dynamichost

import (
	"context"
	"errors"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	kerrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	maykonfluxcidevv1alpha1 "github.com/konflux-ci/may/api/v1alpha1"
	"github.com/konflux-ci/may/pkg/constants"
	"github.com/konflux-ci/may/pkg/runner"
)

var _ = Describe("DynamicHost Controller", func() {
	Context("Main workflow", Ordered, func() {
		var reconciler DynamicHostReconciler
		var typeNamespacedName types.NamespacedName
		var d maykonfluxcidevv1alpha1.DynamicHost
		var ns corev1.Namespace

		BeforeAll(func(ctx context.Context) {
			reconciler = DynamicHostReconciler{
				Client: k8sClient,
				Scheme: k8sClient.Scheme(),
			}

			By("Creating the Namespace")
			ns = corev1.Namespace{
				ObjectMeta: metav1.ObjectMeta{
					GenerateName: "dynamichost-deletion-",
				},
			}
			Expect(k8sClient.Create(ctx, &ns)).To(Succeed())

			By("Creating the DynamicHost")
			d = maykonfluxcidevv1alpha1.DynamicHost{
				ObjectMeta: metav1.ObjectMeta{
					GenerateName: "dynamichost-main-workflow-",
					Namespace:    ns.Name,
				},
				Spec: maykonfluxcidevv1alpha1.DynamicHostSpec{
					HostCoreSpec: maykonfluxcidevv1alpha1.HostCoreSpec{
						Flavor: "flavor",
						Status: maykonfluxcidevv1alpha1.HostStatusPending,
					},
					Runner: maykonfluxcidevv1alpha1.HostSpecRunner{
						Hooks: nil,
						Resources: corev1.ResourceList{
							corev1.ResourceCPU: resource.MustParse("1"),
						},
					},
				},
			}
			Expect(k8sClient.Create(ctx, &d)).To(Succeed())

			typeNamespacedName = client.ObjectKeyFromObject(&d)
		})

		AfterAll(func(ctx context.Context) {
			// TODO(user): Cleanup logic after each test, like removing the resource instance.
			resource := &maykonfluxcidevv1alpha1.DynamicHost{}
			Expect(k8sClient.Get(ctx, typeNamespacedName, resource)).To(Succeed())

			By("Cleaning up any Runner objects associated with a DynamicHost")
			runners := &maykonfluxcidevv1alpha1.RunnerList{}
			Expect(k8sClient.List(ctx, runners)).To(Succeed())
			for _, runner := range runners.Items {
				Expect(k8sClient.Delete(ctx, &runner)).To(Succeed())
			}

			By("Cleanup the specific resource instance DynamicHost")
			h := maykonfluxcidevv1alpha1.DynamicHost{}
			err := k8sClient.Get(ctx, typeNamespacedName, &h)
			Expect(err).To(Or(Not(HaveOccurred()), MatchError(kerrors.IsNotFound, "IsNotFound")))
			if err == nil {
				h.Finalizers = []string{}
				Expect(k8sClient.Update(ctx, &h)).To(Succeed())
				Expect(k8sClient.Delete(ctx, &h)).To(Or(Not(HaveOccurred()), MatchError(kerrors.IsNotFound, "IsNotFound")))
			}
			Expect(k8sClient.Get(ctx, typeNamespacedName, &h)).To(Or(
				Not(HaveOccurred()), MatchError(kerrors.IsNotFound, "IsNotFound")))
		})

		It("ignores not found error", func(ctx context.Context) {
			By("Reconciling a non-existing resource")
			res, err := reconciler.Reconcile(ctx, ctrl.Request{
				NamespacedName: types.NamespacedName{
					Namespace: typeNamespacedName.Namespace, Name: "non-existing"},
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(res).To(BeZero())
		})

		DescribeTable("doesn't ignore non NotFound errors while retrieving the resource", func(ctx context.Context, expectedErr *kerrors.StatusError) {
			By("Reconciling a existing resource")
			reconciler := &DynamicHostReconciler{
				Client: interceptor.NewClient(k8sClient, interceptor.Funcs{
					Get: func(ctx context.Context, client client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
						return expectedErr
					},
				}),
				Scheme: k8sClient.Scheme(),
			}

			res, err := reconciler.Reconcile(ctx, ctrl.Request{
				NamespacedName: typeNamespacedName,
			})
			Expect(err).To(MatchError(expectedErr))
			Expect(res).To(BeZero())
		},
			Entry("InternalError", kerrors.NewInternalError(errors.New("err"))),
			Entry("TimeoutError", kerrors.NewTimeoutError("err", 1)),
			Entry("ServiceUnavailableError", kerrors.NewServiceUnavailable("err")),
			Entry("TooManyRequestError", kerrors.NewTooManyRequestsError("err")),
		)

		It("sets the finalizer", func(ctx context.Context) {
			By("Reconciling the created resource")
			res, err := reconciler.Reconcile(ctx, ctrl.Request{
				NamespacedName: typeNamespacedName,
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(res).To(BeZero())

			d := maykonfluxcidevv1alpha1.DynamicHost{}
			Expect(k8sClient.Get(ctx, typeNamespacedName, &d)).To(Succeed())
			Expect(d.Finalizers).To(And(
				HaveLen(1),
				ContainElement(constants.HostControllerFinalizer),
			))
		})

		It("waits for the driver to move the resource to Ready state", func(ctx context.Context) {
			d := maykonfluxcidevv1alpha1.DynamicHost{}
			Expect(k8sClient.Get(ctx, typeNamespacedName, &d)).To(Succeed())

			By("Reconciling the DynamicHost")
			res, err := reconciler.Reconcile(ctx, ctrl.Request{
				NamespacedName: typeNamespacedName,
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(res).To(BeZero())

			By("Checking nothing changed in the DynamicHost")
			a := d.DeepCopy()
			Expect(k8sClient.Get(ctx, typeNamespacedName, a)).To(Succeed())
			Expect(*a).To(Equal(d))
		})

		It("waits for the driver to move the resource to Ready state while Pending", func(ctx context.Context) {
			By("Setting the DynamicHost's status to Pending")
			d := maykonfluxcidevv1alpha1.DynamicHost{}
			Expect(k8sClient.Get(ctx, typeNamespacedName, &d)).To(Succeed())

			d.Status.State = new(maykonfluxcidevv1alpha1.HostActualStatePending)
			Expect(k8sClient.Status().Update(ctx, &d)).To(Succeed())

			By("Reconciling the DynamicHost")
			res, err := reconciler.Reconcile(ctx, ctrl.Request{
				NamespacedName: typeNamespacedName,
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(res).To(BeZero())

			By("Checking nothing changed in the DynamicHost")
			a := d.DeepCopy()
			Expect(k8sClient.Get(ctx, typeNamespacedName, a)).To(Succeed())
			Expect(*a).To(Equal(d))
		})

		It("should allocate a Runner", func(ctx context.Context) {
			By("Setting the DynamicHost's status to Ready")
			d := maykonfluxcidevv1alpha1.DynamicHost{}
			Expect(k8sClient.Get(ctx, typeNamespacedName, &d)).To(Succeed())
			d.Status.State = new(maykonfluxcidevv1alpha1.HostActualStateReady)
			Expect(k8sClient.Status().Update(ctx, &d)).To(Succeed())

			By("Reconciling the DynamicHost")
			res, err := reconciler.Reconcile(ctx, ctrl.Request{
				NamespacedName: typeNamespacedName,
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(res).To(BeZero())

			By("Checking the Runner is created")
			r := maykonfluxcidevv1alpha1.Runner{}
			Expect(k8sClient.Get(ctx, typeNamespacedName, &r)).To(Succeed())
			Expect(&r).To(Satisfy(controllerutil.HasControllerReference))
			Expect(r.OwnerReferences).To(
				Satisfy(func(oo []metav1.OwnerReference) bool {
					ok, err := controllerutil.HasOwnerReference(oo, &d, k8sClient.Scheme())
					Expect(err).NotTo(HaveOccurred())
					return ok
				}),
			)
		})

		It("propagates the runner info in status", func(ctx context.Context) {
			By("Reconciling the DynamicHost")
			res, err := reconciler.Reconcile(ctx, ctrl.Request{
				NamespacedName: typeNamespacedName,
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(res).To(BeZero())

			By("Checking the Runner info in status")
			d := maykonfluxcidevv1alpha1.DynamicHost{}
			Expect(k8sClient.Get(ctx, typeNamespacedName, &d)).To(Succeed())
			Expect(d.Status.Runners.Ready).To(Equal(0))
			Expect(d.Status.Runners.NotReady).To(Equal(1))
		})

		It("propagates the Runner's info in DynamicHost's status", func(ctx context.Context) {
			By("Moving the Runner to Ready")
			r := maykonfluxcidevv1alpha1.Runner{}
			Expect(k8sClient.Get(ctx, typeNamespacedName, &r)).To(Succeed())
			r.Labels["tekton.dev/pipeline"] = "my-pipelinerun"
			Expect(k8sClient.Update(ctx, &r)).To(Succeed())
			Expect(runner.SetReady(&r)).To(BeTrue())
			Expect(k8sClient.Status().Update(ctx, &r)).To(Succeed())

			By("Reconciling the DynamicHost")
			res, err := reconciler.Reconcile(ctx, ctrl.Request{
				NamespacedName: typeNamespacedName,
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(res).To(BeZero())

			By("Checking the Runner info in status")
			d := maykonfluxcidevv1alpha1.DynamicHost{}
			Expect(k8sClient.Get(ctx, typeNamespacedName, &d)).To(Succeed())
			Expect(d.Status.Runners.Ready).To(Equal(1))
			Expect(d.Status.Runners.NotReady).To(Equal(0))
			Expect(d.Status.Pipeline).To(Equal(r.Labels["tekton.dev/pipeline"]))
		})

		When("The runner is marked for deletion", Ordered, func() {
			BeforeAll(func(ctx context.Context) {
				By("Deleting the Runner")
				r := maykonfluxcidevv1alpha1.Runner{}
				Expect(k8sClient.Get(ctx, typeNamespacedName, &r)).To(Succeed())
				Expect(k8sClient.Delete(ctx, &r)).To(Succeed())
				Expect(k8sClient.Get(ctx, typeNamespacedName, &r)).To(Succeed())
				Expect(r.DeletionTimestamp).ToNot(BeNil())
				Expect(r.DeletionTimestamp.Time).To(BeTemporally("<", time.Now(), 1*time.Second))
			})

			It("moves the DynamicHost to Draining", func(ctx context.Context) {
				By("Reconciling the DynamicHost")
				res, err := reconciler.Reconcile(ctx, ctrl.Request{
					NamespacedName: typeNamespacedName,
				})
				Expect(err).NotTo(HaveOccurred())
				Expect(res).To(BeZero())

				By("Checking DynamicHost status")
				d := maykonfluxcidevv1alpha1.DynamicHost{}
				Expect(k8sClient.Get(ctx, typeNamespacedName, &d)).To(Succeed())
				Expect(d.Status.Runners.Ready).To(Equal(1))
				Expect(d.Status.Runners.NotReady).To(Equal(0))
				Expect(d.Status.State).To(Equal(new(maykonfluxcidevv1alpha1.HostActualStateDraining)))
			})

			It("removes the finalizer on the Runner", func(ctx context.Context) {
				Expect(fetchRunners(ctx, k8sClient, typeNamespacedName).Items).To(HaveLen(1))

				By("Reconciling the DynamicHost")
				res, err := reconciler.Reconcile(ctx, ctrl.Request{
					NamespacedName: typeNamespacedName,
				})
				Expect(err).NotTo(HaveOccurred())
				Expect(res).To(BeZero())

				By("Checking DynamicHost status")
				d := maykonfluxcidevv1alpha1.DynamicHost{}
				Expect(k8sClient.Get(ctx, typeNamespacedName, &d)).To(Succeed())
				Expect(d.Status.Runners.Ready).To(Equal(1))
				Expect(d.Status.Runners.NotReady).To(Equal(0))
				Expect(d.Status.State).To(Equal(new(maykonfluxcidevv1alpha1.HostActualStateDraining)))
				Expect(fetchRunners(ctx, k8sClient, typeNamespacedName).Items).To(BeEmpty())
			})

			It("updates the DynamicHost's Status to Drained", func(ctx context.Context) {
				By("Reconciling the DynamicHost")
				res, err := reconciler.Reconcile(ctx, ctrl.Request{
					NamespacedName: typeNamespacedName,
				})
				Expect(err).NotTo(HaveOccurred())
				Expect(res).To(BeZero())

				By("Checking DynamicHost status")
				d := maykonfluxcidevv1alpha1.DynamicHost{}
				Expect(k8sClient.Get(ctx, typeNamespacedName, &d)).To(Succeed())
				Expect(d.Status.Runners.Ready).To(Equal(0))
				Expect(d.Status.Runners.NotReady).To(Equal(0))
				Expect(d.Status.State).To(Equal(new(maykonfluxcidevv1alpha1.HostActualStateDrained)))
			})

			It("does nothing when the DynamicHost is Drained", func(ctx context.Context) {
				By("Retrieving the DynamicHost")
				ed := maykonfluxcidevv1alpha1.DynamicHost{}
				Expect(k8sClient.Get(ctx, typeNamespacedName, &ed)).To(Succeed())

				By("Reconciling the DynamicHost")
				res, err := reconciler.Reconcile(ctx, ctrl.Request{
					NamespacedName: typeNamespacedName,
				})
				Expect(err).NotTo(HaveOccurred())
				Expect(res).To(BeZero())

				By("Checking DynamicHost status")
				ad := ed.DeepCopy()
				Expect(k8sClient.Get(ctx, typeNamespacedName, ad)).To(Succeed())
				Expect(ed).To(Equal(*ad))
			})
		})
	})

	Context("DynamicHost deletion", func() {
		var reconciler DynamicHostReconciler
		var typeNamespacedName types.NamespacedName
		var d maykonfluxcidevv1alpha1.DynamicHost
		var ns corev1.Namespace

		BeforeEach(func(ctx context.Context) {
			reconciler = DynamicHostReconciler{
				Client: k8sClient,
				Scheme: k8sClient.Scheme(),
			}

			By("Creating the Namespace")
			ns = corev1.Namespace{
				ObjectMeta: metav1.ObjectMeta{
					GenerateName: "dynamichost-deletion-",
				},
			}
			Expect(k8sClient.Create(ctx, &ns)).To(Succeed())

			By("Creating the DynamicHost")
			d = maykonfluxcidevv1alpha1.DynamicHost{
				ObjectMeta: metav1.ObjectMeta{
					GenerateName: "test-resource-",
					Namespace:    ns.Name,
					Finalizers:   []string{constants.HostControllerFinalizer},
				},
				Spec: maykonfluxcidevv1alpha1.DynamicHostSpec{
					HostCoreSpec: maykonfluxcidevv1alpha1.HostCoreSpec{
						Flavor: "flavor",
						Status: maykonfluxcidevv1alpha1.HostStatusPending,
					},
					Runner: maykonfluxcidevv1alpha1.HostSpecRunner{
						Hooks: nil,
						Resources: corev1.ResourceList{
							corev1.ResourceCPU: resource.MustParse("1"),
						},
					},
				},
			}
			Expect(k8sClient.Create(ctx, &d)).To(Succeed())
			Expect(k8sClient.Delete(ctx, &d)).To(Succeed())

			typeNamespacedName = client.ObjectKeyFromObject(&d)

			// Ensure Runners exists
			Expect(reconciler.ensureRunnerExists(ctx, &d)).To(Succeed())
			rr := fetchRunners(ctx, k8sClient, typeNamespacedName)
			Expect(rr.Items).To(HaveLen(1))
			Expect(runner.IsReady(rr.Items[0])).To(BeFalse())
		})

		AfterEach(func(ctx context.Context) {
			By("Cleaning up any Runner objects associated with a DynamicHost")
			rr := fetchRunners(ctx, k8sClient, typeNamespacedName)
			for _, r := range rr.Items {
				if len(r.Finalizers) > 0 {
					r.Finalizers = []string{}
					Expect(k8sClient.Update(ctx, &r)).To(Succeed())
				}
				Expect(k8sClient.Delete(ctx, &r)).To(Or(Succeed(), MatchError(kerrors.IsNotFound, "IsNotFound")))
				Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(&r), &maykonfluxcidevv1alpha1.Runner{})).To(
					MatchError(kerrors.IsNotFound, "IsNotFound"))
			}

			By("Cleaning up the specific resource instance DynamicHost")
			h := maykonfluxcidevv1alpha1.DynamicHost{}
			err := k8sClient.Get(ctx, typeNamespacedName, &h)
			Expect(err).To(Or(Not(HaveOccurred()), MatchError(kerrors.IsNotFound, "IsNotFound")))
			if err == nil {
				h.Finalizers = []string{}
				Expect(k8sClient.Update(ctx, &h)).To(Succeed())
				Expect(k8sClient.Delete(ctx, &h)).To(Or(Not(HaveOccurred()), MatchError(kerrors.IsNotFound, "IsNotFound")))
			}
			Expect(k8sClient.Get(ctx, typeNamespacedName, &h)).To(Or(
				Not(HaveOccurred()), MatchError(kerrors.IsNotFound, "IsNotFound")))
		})

		It("deletes the non-ready Runner", func(ctx context.Context) {
			By("Reconciling the DynamicHost")
			res, err := reconciler.Reconcile(ctx, ctrl.Request{NamespacedName: typeNamespacedName})
			Expect(res).To(BeZero())
			Expect(err).NotTo(HaveOccurred())

			By("Checking the Runners are flagged for deletion")
			rr := fetchRunners(ctx, k8sClient, typeNamespacedName)
			Expect(rr.Items).To(And(
				HaveLen(1),
				HaveEach(And(
					WithTransform(func(r maykonfluxcidevv1alpha1.Runner) []string { return r.Finalizers },
						And(HaveLen(1), ContainElement(constants.HostControllerFinalizer))),
					WithTransform(func(r maykonfluxcidevv1alpha1.Runner) *metav1.Time { return r.DeletionTimestamp }, Not(BeNil())),
				)),
			))

			By("Reconciling the DynamicHost")
			res, err = reconciler.Reconcile(ctx, ctrl.Request{NamespacedName: typeNamespacedName})
			Expect(res).To(BeZero())
			Expect(err).NotTo(HaveOccurred())

			By("Checking the host finalizer is removed from the host")
			rr = fetchRunners(ctx, k8sClient, typeNamespacedName)
			Expect(rr.Items).To(BeEmpty())
		})

		It("deletes a finalizing Runner", func(ctx context.Context) {
			By("adding a dummy finalizer to the runners")
			orr := fetchRunners(ctx, k8sClient, typeNamespacedName)
			for _, r := range orr.Items {
				Expect(r.DeletionTimestamp).To(BeZero())
				r.Finalizers = append(r.Finalizers, "my-finalizer")
				Expect(k8sClient.Update(ctx, &r)).To(Succeed())
			}

			By("Reconciling the DynamicHost")
			res, err := reconciler.Reconcile(ctx, ctrl.Request{NamespacedName: typeNamespacedName})
			Expect(res).To(BeZero())
			Expect(err).NotTo(HaveOccurred())

			By("Checking no Runner is gone and they are all flagged for deletion")
			rr := fetchRunners(ctx, k8sClient, typeNamespacedName)
			Expect(rr.Items).To(And(
				HaveLen(len(orr.Items)),
				HaveEach(And(
					WithTransform(func(r maykonfluxcidevv1alpha1.Runner) []string { return r.Finalizers },
						And(HaveLen(2), ContainElement(constants.HostControllerFinalizer), ContainElement("my-finalizer"))),
					WithTransform(func(r maykonfluxcidevv1alpha1.Runner) *metav1.Time { return r.DeletionTimestamp }, Not(BeNil())),
				)),
			))

			By("Reconciling the DynamicHost")
			res, err = reconciler.Reconcile(ctx, ctrl.Request{NamespacedName: typeNamespacedName})
			Expect(res).To(BeZero())
			Expect(err).NotTo(HaveOccurred())

			By("Checking the host finalizer is removed from the runners")
			rr = fetchRunners(ctx, k8sClient, typeNamespacedName)
			Expect(rr.Items).To(And(
				HaveLen(len(orr.Items)),
				HaveEach(And(
					WithTransform(func(r maykonfluxcidevv1alpha1.Runner) []string { return r.Finalizers },
						And(HaveLen(1), ContainElement("my-finalizer"))),
					WithTransform(func(r maykonfluxcidevv1alpha1.Runner) *metav1.Time { return r.DeletionTimestamp }, Not(BeNil())),
				)),
			))

			By("Checking the DynamicHost still exists")
			Expect(k8sClient.Get(ctx, typeNamespacedName, &maykonfluxcidevv1alpha1.DynamicHost{})).
				Error().NotTo(HaveOccurred())

			By("Removing the finalizers on the runners")
			for _, r := range rr.Items {
				r.Finalizers = []string{}
				Expect(k8sClient.Update(ctx, &r)).To(Succeed())
			}
			Expect(fetchRunners(ctx, k8sClient, typeNamespacedName).Items).To(BeEmpty())

			By("Reconciling the DynamicHost")
			res, err = reconciler.Reconcile(ctx, ctrl.Request{NamespacedName: typeNamespacedName})
			Expect(res).To(BeZero())
			Expect(err).NotTo(HaveOccurred())

			By("Checking the DynamicHost is deleted")
			Expect(k8sClient.Get(ctx, typeNamespacedName, &maykonfluxcidevv1alpha1.DynamicHost{})).
				Error().To(MatchError(kerrors.IsNotFound, "IsNotFound"))
		})
	})

	Context("Kube Client errors", func() {
		var typeNamespacedName types.NamespacedName
		var d maykonfluxcidevv1alpha1.DynamicHost
		var ns corev1.Namespace

		BeforeEach(func(ctx context.Context) {
			By("Creating the Namespace")
			ns = corev1.Namespace{
				ObjectMeta: metav1.ObjectMeta{
					GenerateName: "dynamichost-deletion-",
				},
			}
			Expect(k8sClient.Create(ctx, &ns)).To(Succeed())

			By("Creating the DynamicHost")
			d = maykonfluxcidevv1alpha1.DynamicHost{
				ObjectMeta: metav1.ObjectMeta{
					GenerateName: "test-resource-",
					Namespace:    ns.Name,
					Finalizers:   []string{constants.HostControllerFinalizer},
				},
				Spec: maykonfluxcidevv1alpha1.DynamicHostSpec{
					HostCoreSpec: maykonfluxcidevv1alpha1.HostCoreSpec{
						Flavor: "flavor",
						Status: maykonfluxcidevv1alpha1.HostStatusPending,
					},
					Runner: maykonfluxcidevv1alpha1.HostSpecRunner{
						Hooks: nil,
						Resources: corev1.ResourceList{
							corev1.ResourceCPU: resource.MustParse("1"),
						},
					},
				},
			}
			Expect(k8sClient.Create(ctx, &d)).To(Succeed())

			typeNamespacedName = client.ObjectKeyFromObject(&d)
		})

		AfterEach(func(ctx context.Context) {
			By("Cleaning up any Runner objects associated with a DynamicHost")
			rr := fetchRunners(ctx, k8sClient, typeNamespacedName)
			for _, r := range rr.Items {
				if len(r.Finalizers) > 0 {
					r.Finalizers = []string{}
					Expect(k8sClient.Update(ctx, &r)).To(Succeed())
				}
				Expect(k8sClient.Delete(ctx, &r)).To(Or(Succeed(), MatchError(kerrors.IsNotFound, "IsNotFound")))
				Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(&r), &maykonfluxcidevv1alpha1.Runner{})).To(
					MatchError(kerrors.IsNotFound, "IsNotFound"))
			}

			By("Cleaning up the specific resource instance DynamicHost")
			h := maykonfluxcidevv1alpha1.DynamicHost{}
			err := k8sClient.Get(ctx, typeNamespacedName, &h)
			Expect(err).To(Or(Not(HaveOccurred()), MatchError(kerrors.IsNotFound, "IsNotFound")))
			if err == nil {
				h.Finalizers = []string{}
				Expect(k8sClient.Update(ctx, &h)).To(Succeed())
				Expect(k8sClient.Delete(ctx, &h)).To(Or(Not(HaveOccurred()), MatchError(kerrors.IsNotFound, "IsNotFound")))
			}
			Expect(k8sClient.Get(ctx, typeNamespacedName, &h)).To(Or(
				Not(HaveOccurred()), MatchError(kerrors.IsNotFound, "IsNotFound")))
		})

		When("draining", func() {
			DescribeTable("forwards the error while retrieving the Runner", func(ctx context.Context, expectedErr error) {
				reconciler := DynamicHostReconciler{
					Client: interceptor.NewClient(k8sClient, interceptor.Funcs{
						Get: func(ctx context.Context, client client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
							_, ok := obj.(*maykonfluxcidevv1alpha1.Runner)
							if ok && key.Name == typeNamespacedName.Name && key.Namespace == typeNamespacedName.Namespace {
								return expectedErr
							}
							return client.Get(ctx, key, obj, opts...)
						},
					}),
					Scheme: k8sClient.Scheme(),
				}

				By("creating the Host's Runner")
				Expect((&DynamicHostReconciler{
					Client: k8sClient,
					Scheme: k8sClient.Scheme(),
				}).ensureRunnerExists(ctx, &d)).To(Succeed())
				rr := fetchRunners(ctx, k8sClient, typeNamespacedName)
				Expect(rr.Items).To(HaveLen(1))
				Expect(runner.IsReady(rr.Items[0])).To(BeFalse())

				By("Set the Draining state")
				h := maykonfluxcidevv1alpha1.DynamicHost{}
				Expect(k8sClient.Get(ctx, typeNamespacedName, &h)).To(Succeed())
				h.Status.State = new(maykonfluxcidevv1alpha1.HostActualStateDraining)
				Expect(k8sClient.Status().Update(ctx, &h)).To(Succeed())

				By("Reconciling the DynamicHost")
				res, err := reconciler.Reconcile(ctx, ctrl.Request{NamespacedName: typeNamespacedName})
				Expect(res).To(BeZero())
				Expect(err).To(MatchError(expectedErr))
			},
				Entry("InternalError", kerrors.NewInternalError(errors.New("err"))),
				Entry("TimeoutError", kerrors.NewTimeoutError("err", 1)),
				Entry("ServiceUnavailableError", kerrors.NewServiceUnavailable("err")),
				Entry("TooManyRequestError", kerrors.NewTooManyRequestsError("err")),
			)

			DescribeTable("forwards the error while updating the Runner's Status", func(ctx context.Context, expectedErr error) {
				reconciler := DynamicHostReconciler{
					Client: interceptor.NewClient(k8sClient, interceptor.Funcs{
						SubResourceUpdate: func(ctx context.Context, client client.Client, subResourceName string, obj client.Object, opts ...client.SubResourceUpdateOption) error {
							_, ok := obj.(*maykonfluxcidevv1alpha1.DynamicHost)
							if ok && obj.GetName() == typeNamespacedName.Name && obj.GetNamespace() == typeNamespacedName.Namespace {
								return expectedErr
							}
							return client.SubResource(subResourceName).Update(ctx, obj, opts...)
						},
					}),
					Scheme: k8sClient.Scheme(),
				}

				By("Set the Draining state")
				h := maykonfluxcidevv1alpha1.DynamicHost{}
				Expect(k8sClient.Get(ctx, typeNamespacedName, &h)).To(Succeed())
				h.Status.State = new(maykonfluxcidevv1alpha1.HostActualStateDraining)
				Expect(k8sClient.Status().Update(ctx, &h)).To(Succeed())

				By("Reconciling the DynamicHost")
				res, err := reconciler.Reconcile(ctx, ctrl.Request{NamespacedName: typeNamespacedName})
				Expect(res).To(BeZero())
				Expect(err).To(MatchError(expectedErr))
			},
				Entry("InternalError", kerrors.NewInternalError(errors.New("err"))),
				Entry("TimeoutError", kerrors.NewTimeoutError("err", 1)),
				Entry("ServiceUnavailableError", kerrors.NewServiceUnavailable("err")),
				Entry("TooManyRequestError", kerrors.NewTooManyRequestsError("err")),
			)
		})

		When("finalizing", func() {
			DescribeTable("forwards the error while retrieving the Runner", func(ctx context.Context, expectedErr error) {
				reconciler := DynamicHostReconciler{
					Client: interceptor.NewClient(k8sClient, interceptor.Funcs{
						Get: func(ctx context.Context, client client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
							_, ok := obj.(*maykonfluxcidevv1alpha1.Runner)
							if ok && key.Name == typeNamespacedName.Name && key.Namespace == typeNamespacedName.Namespace {
								return expectedErr
							}
							return client.Get(ctx, key, obj, opts...)
						},
					}),
					Scheme: k8sClient.Scheme(),
				}

				By("Mark the DynamicHost for deletion")
				h := maykonfluxcidevv1alpha1.DynamicHost{}
				Expect(k8sClient.Get(ctx, typeNamespacedName, &h)).To(Succeed())
				Expect(k8sClient.Delete(ctx, &h)).To(Succeed())

				By("Reconciling the DynamicHost")
				res, err := reconciler.Reconcile(ctx, ctrl.Request{NamespacedName: typeNamespacedName})
				Expect(res).To(BeZero())
				Expect(err).To(MatchError(expectedErr))
			},
				Entry("InternalError", kerrors.NewInternalError(errors.New("err"))),
				Entry("TimeoutError", kerrors.NewTimeoutError("err", 1)),
				Entry("ServiceUnavailableError", kerrors.NewServiceUnavailable("err")),
				Entry("TooManyRequestError", kerrors.NewTooManyRequestsError("err")),
			)
		})
	})
})

func fetchRunners(ctx context.Context, cli client.Client, host types.NamespacedName) maykonfluxcidevv1alpha1.RunnerList {
	GinkgoHelper()

	runners := maykonfluxcidevv1alpha1.RunnerList{}
	Expect(cli.List(
		ctx,
		&runners,
		client.InNamespace(host.Namespace),
		client.MatchingLabels{constants.HostLabel: host.Name},
	)).To(Succeed())

	return runners
}
