package generic

import (
	"context"
	"errors"
	"slices"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	kerrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	maykonfluxcidevv1alpha1 "github.com/konflux-ci/may/api/v1alpha1"
	"github.com/konflux-ci/may/pkg/driver/generic/mocks"
	"go.uber.org/mock/gomock"
)

var _ = Describe("GenerichostController", func() {
	GenericHostContext[*maykonfluxcidevv1alpha1.StaticHost]("StaticHost")
	GenericHostContext[*maykonfluxcidevv1alpha1.DynamicHost]("DynamicHost")
})

func GenericHostContext[T GenericHost](name string) {
	Context(name, func() {
		type vm struct{}

		finalizer := "test/finalizer"
		var vmClient *mocks.MockVMClient[*vm]
		var vmClientBuilderOverwrite func(
			ctx context.Context,
			crClient client.Client,
			name, namespace string,
			hostSpec maykonfluxcidevv1alpha1.HostCoreSpec,
		) (Client[*vm], error)

		var reconciler Reconciler
		var host T

		BeforeEach(func(ctx context.Context) {
			ctrl := gomock.NewController(GinkgoT())

			vmClient = mocks.NewMockVMClient[*vm](ctrl)
			vmClientBuilder := func(
				ctx context.Context,
				crClient client.Client,
				name, namespace string,
				hostSpec maykonfluxcidevv1alpha1.HostCoreSpec,
			) (Client[*vm], error) {
				if vmClientBuilderOverwrite != nil {
					return vmClientBuilderOverwrite(ctx, crClient, name, namespace, hostSpec)
				}
				return vmClient, nil
			}

			reconciler = NewGenericHostReconciler[T](
				k8sClient,
				scheme.Scheme,
				"statichost-reconciler-name",
				labels.Set{},
				vmClientBuilder,
				finalizer,
			)
		})

		AfterEach(func() {
			vmClientBuilderOverwrite = nil
		})

		It("doesn't return error for not existing resources", func(ctx context.Context) {
			req := ctrl.Request{NamespacedName: types.NamespacedName{
				Namespace: "default",
				Name:      "not-existing",
			}}
			res, err := reconciler.Reconcile(ctx, req)
			Expect(res).To(BeZero())
			Expect(err).NotTo(HaveOccurred())
		})

		When("initializing a new resource", Ordered, func() {
			BeforeAll(func(ctx context.Context) {
				host = newInitResource[T]()
				Expect(k8sClient.Create(ctx, host)).To(Succeed())
			})

			AfterAll(func(ctx context.Context) {
				Expect(k8sClient.Delete(ctx, host)).To(Succeed())
			})

			Context("initializing the resource", func() {
				It("sets the finalizer", func(ctx context.Context) {
					req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(host)}
					oh := newHost[T]()
					Expect(k8sClient.Get(ctx, req.NamespacedName, oh)).To(Succeed())

					By("reconciling the un-initialized resource")
					res, err := reconciler.Reconcile(ctx, req)
					Expect(res).To(BeZero())
					Expect(err).NotTo(HaveOccurred())

					By("checking that the finalizer was set")
					// check that the finalizer was added
					h := newHost[T]()
					Expect(k8sClient.Get(ctx, req.NamespacedName, h)).To(Succeed())
					Expect(h.GetFinalizers()).To(ContainElement(finalizer))

					// check that nothing else changed in spec or status
					controllerutil.AddFinalizer(oh, finalizer)
					Expect(getSpec(h)).To(Equal(getSpec(oh)))
					Expect(getStatus(h)).To(Equal(getStatus(oh)))
				})

				//nolint:dupl // this is an ordered suite. The state is changed by this step.
				It("sets the status", func(ctx context.Context) {
					req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(host)}
					oh := newHost[T]()
					Expect(k8sClient.Get(ctx, req.NamespacedName, oh)).To(Succeed())

					By("reconciling the partially initialized resource")
					res, err := reconciler.Reconcile(ctx, req)
					Expect(res).To(BeZero())
					Expect(err).NotTo(HaveOccurred())

					By("checking that the status was set")
					// check that the finalizer was added
					h := newHost[T]()
					Expect(k8sClient.Get(ctx, req.NamespacedName, h)).To(Succeed())
					Expect(*getState(h)).To(Equal(maykonfluxcidevv1alpha1.HostActualStatePending))

					// check that nothing else changed in spec or status
					setActualState(oh, new(maykonfluxcidevv1alpha1.HostActualStatePending))
					Expect(getSpec(h)).To(Equal(getSpec(oh)))
					Expect(getStatus(h)).To(Equal(getStatus(oh)))
				})
			})

			Context("desired Pending resource", func() {
				//nolint:dupl // this is an ordered suite. The state is changed by the previous step.
				It("does nothing", func(ctx context.Context) {
					req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(host)}
					oh := newHost[T]()
					Expect(k8sClient.Get(ctx, req.NamespacedName, oh)).To(Succeed())

					By("reconciling the initialized resource")
					res, err := reconciler.Reconcile(ctx, req)
					Expect(res).To(BeZero())
					Expect(err).NotTo(HaveOccurred())

					By("checking that the status was set")
					// check that the finalizer was added
					h := newHost[T]()
					Expect(k8sClient.Get(ctx, req.NamespacedName, h)).To(Succeed())
					Expect(*getState(h)).To(Equal(maykonfluxcidevv1alpha1.HostActualStatePending))

					// check that nothing changed in spec or status
					setActualState(oh, new(maykonfluxcidevv1alpha1.HostActualStatePending))
					Expect(getSpec(h)).To(Equal(getSpec(oh)))
					Expect(getStatus(h)).To(Equal(getStatus(oh)))
				})

				Context("Host is ready", func() {
					var originalState *maykonfluxcidevv1alpha1.HostActualState
					var req ctrl.Request

					BeforeAll(func(ctx context.Context) {
						req = ctrl.Request{NamespacedName: client.ObjectKeyFromObject(host)}
						Expect(k8sClient.Get(ctx, req.NamespacedName, host)).To(Succeed(), req)
						originalState = getState(host)
						setActualState(host, new(maykonfluxcidevv1alpha1.HostActualStateReady))
						Expect(k8sClient.Status().Update(ctx, host)).To(Succeed())
					})

					AfterAll(func(ctx context.Context) {
						Expect(k8sClient.Get(ctx, req.NamespacedName, host)).To(Succeed(), req)
						setActualState(host, originalState)
						Expect(k8sClient.Status().Update(ctx, host)).To(Succeed())
					})

					It("skips if already at Ready state", func(ctx context.Context) {
						oh := newHost[T]()
						Expect(k8sClient.Get(ctx, req.NamespacedName, oh)).To(Succeed())

						vmClient.EXPECT().CreateInstance(ctx).Times(0)
						vmClient.EXPECT().GetExternalIPs(ctx).Times(0)

						By("reconciling the initialized resource")
						res, err := reconciler.Reconcile(ctx, req)
						Expect(res).To(BeZero())
						Expect(err).NotTo(HaveOccurred())

						By("checking that nothing unexpected changed on the resource")
						h := newHost[T]()
						Expect(k8sClient.Get(ctx, req.NamespacedName, h)).To(Succeed())
						Expect(getSpec(h)).To(Equal(getSpec(oh)))
						Expect(getStatus(h)).To(Equal(getStatus(oh)))
					})
				})
			})

			Context("desired Ready resource", func() {
				BeforeAll(func(ctx context.Context) {
					req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(host)}
					Expect(k8sClient.Get(ctx, req.NamespacedName, host)).To(Succeed(), req)
					setRequestedStatus(host, maykonfluxcidevv1alpha1.HostStatusReady)
					Expect(k8sClient.Update(ctx, host)).To(Succeed())
				})

				It("propagates any error raised while building the client", func(ctx context.Context) {
					req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(host)}
					expectedErr := errors.New("my err")

					//nolint:unparam // Interface compliance requires returning both values
					vmClientBuilderOverwrite = func(
						_ context.Context,
						_ client.Client,
						_, _ string,
						_ maykonfluxcidevv1alpha1.HostCoreSpec,
					) (Client[*vm], error) {
						return nil, expectedErr
					}
					oh := newHost[T]()
					Expect(k8sClient.Get(ctx, req.NamespacedName, oh)).To(Succeed())

					vmClient.EXPECT().CreateInstance(ctx).Times(0)
					vmClient.EXPECT().GetExternalIPs(ctx).Times(0)

					By("reconciling the initialized resource")
					res, err := reconciler.Reconcile(ctx, req)
					Expect(res).To(BeZero())
					Expect(err).To(MatchError(expectedErr))

					By("checking that nothing changed on the resource")
					h := newHost[T]()
					Expect(k8sClient.Get(ctx, req.NamespacedName, h)).To(Succeed())
					Expect(h).To(Equal(oh))
				})

				It("propagates any error raised while retrieving the VM's ExternalIPs", func(ctx context.Context) {
					req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(host)}
					expectedErr := errors.New("my err")
					oh := newHost[T]()
					Expect(k8sClient.Get(ctx, req.NamespacedName, oh)).To(Succeed())

					vmClient.EXPECT().CreateInstance(ctx).Times(0)
					vmClient.EXPECT().GetExternalIPs(ctx).Times(1).Return(nil, false, expectedErr)

					By("reconciling the initialized resource")
					res, err := reconciler.Reconcile(ctx, req)
					Expect(res).To(BeZero())
					Expect(err).To(MatchError(expectedErr))

					By("checking that nothing changed on the resource")
					h := newHost[T]()
					Expect(k8sClient.Get(ctx, req.NamespacedName, h)).To(Succeed())
					Expect(h).To(Equal(oh))
				})

				It("propagates any error raised while creating the VM", func(ctx context.Context) {
					req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(host)}
					expectedErr := errors.New("my err")
					oh := newHost[T]()
					Expect(k8sClient.Get(ctx, req.NamespacedName, oh)).To(Succeed())

					vmClient.EXPECT().CreateInstance(ctx).Times(1).Return(expectedErr)
					vmClient.EXPECT().GetExternalIPs(ctx).Times(1).Return(nil, false, nil)

					By("reconciling the initialized resource")
					res, err := reconciler.Reconcile(ctx, req)
					Expect(res).To(BeZero())
					Expect(err).To(MatchError(expectedErr))

					By("checking that nothing changed on the resource")
					h := newHost[T]()
					Expect(k8sClient.Get(ctx, req.NamespacedName, h)).To(Succeed())
					Expect(h).To(Equal(oh))
				})

				It("creates the VM", func(ctx context.Context) {
					req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(host)}
					oh := newHost[T]()
					Expect(k8sClient.Get(ctx, req.NamespacedName, oh)).To(Succeed())

					vmClient.EXPECT().CreateInstance(ctx).Times(1).Return(nil)
					vmClient.EXPECT().GetExternalIPs(ctx).Times(1).Return(nil, false, nil)

					By("reconciling the initialized resource")
					res, err := reconciler.Reconcile(ctx, req)
					Expect(res.RequeueAfter).To(Equal(10 * time.Second))
					Expect(err).NotTo(HaveOccurred())

					By("checking that nothing changed on the resource")
					h := newHost[T]()
					Expect(k8sClient.Get(ctx, req.NamespacedName, h)).To(Succeed())
					Expect(h).To(Equal(oh))
				})

				It("requeues if externalIPs are not available yet", func(ctx context.Context) {
					req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(host)}
					ips := []string{}

					oh := newHost[T]()
					Expect(k8sClient.Get(ctx, req.NamespacedName, oh)).To(Succeed())

					vmClient.EXPECT().CreateInstance(ctx).Times(0).Return(nil)
					vmClient.EXPECT().GetExternalIPs(ctx).Times(1).Return(ips, true, nil)

					By("reconciling the initialized resource")
					res, err := reconciler.Reconcile(ctx, req)
					Expect(res.RequeueAfter).To(Equal(5 * time.Second))
					Expect(err).NotTo(HaveOccurred())

					By("checking that nothing changed on the resource")
					h := newHost[T]()
					Expect(k8sClient.Get(ctx, req.NamespacedName, h)).To(Succeed())
					Expect(getSpec(h)).To(Equal(getSpec(oh)))
					Expect(getStatus(h)).To(Equal(getStatus(oh)))
				})

				It("stores the ExternalIPs in the status", func(ctx context.Context) {
					req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(host)}
					ips := []string{"10.0.0.10", "10.0.0.30", "10.0.0.2"}
					sortedIPs := slices.Clone(ips)
					slices.Sort(sortedIPs)

					oh := newHost[T]()
					Expect(k8sClient.Get(ctx, req.NamespacedName, oh)).To(Succeed())

					vmClient.EXPECT().CreateInstance(ctx).Times(0).Return(nil)
					vmClient.EXPECT().GetExternalIPs(ctx).Times(1).Return(ips, true, nil)

					By("reconciling the initialized resource")
					res, err := reconciler.Reconcile(ctx, req)
					Expect(res).To(BeZero())
					Expect(err).NotTo(HaveOccurred())

					By("checking that nothing unexpected changed on the resource")
					h := newHost[T]()
					Expect(k8sClient.Get(ctx, req.NamespacedName, h)).To(Succeed())
					Expect(getSpec(h)).To(Equal(getSpec(oh)))
					Expect(getExternalAddresses(h)).To(Equal(sortedIPs))
					setExternalAddresses(oh, sortedIPs...)
					Expect(getStatus(h)).To(Equal(getStatus(oh)))
				})

				It("nothing happens if ExternalIPs don't change", func(ctx context.Context) {
					req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(host)}

					oh := newHost[T]()
					Expect(k8sClient.Get(ctx, req.NamespacedName, oh)).To(Succeed())

					vmClient.EXPECT().CreateInstance(ctx).Times(0).Return(nil)
					vmClient.EXPECT().GetExternalIPs(ctx).Times(1).Return(getExternalAddresses(oh), true, nil)

					By("reconciling the initialized resource")
					res, err := reconciler.Reconcile(ctx, req)
					Expect(res).To(BeZero())
					Expect(err).NotTo(HaveOccurred())

					By("checking that nothing unexpected changed on the resource")
					h := newHost[T]()
					Expect(k8sClient.Get(ctx, req.NamespacedName, h)).To(Succeed())
					Expect(getSpec(h)).To(Equal(getSpec(oh)))
					Expect(getStatus(h)).To(Equal(getStatus(oh)))
				})

				Context("Host is ready", func() {
					var originalState *maykonfluxcidevv1alpha1.HostActualState
					var req ctrl.Request

					BeforeAll(func(ctx context.Context) {
						req = ctrl.Request{NamespacedName: client.ObjectKeyFromObject(host)}
						Expect(k8sClient.Get(ctx, req.NamespacedName, host)).To(Succeed(), req)
						originalState = getState(host)
						setActualState(host, new(maykonfluxcidevv1alpha1.HostActualStateReady))
						Expect(k8sClient.Status().Update(ctx, host)).To(Succeed())
					})

					AfterAll(func(ctx context.Context) {
						Expect(k8sClient.Get(ctx, req.NamespacedName, host)).To(Succeed(), req)
						setActualState(host, originalState)
						Expect(k8sClient.Status().Update(ctx, host)).To(Succeed())
					})

					It("skips if already at Ready state", func(ctx context.Context) {
						Expect(k8sClient.Get(ctx, req.NamespacedName, host)).To(Succeed(), req)
						setActualState(host, new(maykonfluxcidevv1alpha1.HostActualStateReady))
						Expect(k8sClient.Status().Update(ctx, host)).To(Succeed())

						oh := newHost[T]()
						Expect(k8sClient.Get(ctx, req.NamespacedName, oh)).To(Succeed())

						vmClient.EXPECT().CreateInstance(ctx).Times(0)
						vmClient.EXPECT().GetExternalIPs(ctx).Times(0)

						By("reconciling the initialized resource")
						res, err := reconciler.Reconcile(ctx, req)
						Expect(res).To(BeZero())
						Expect(err).NotTo(HaveOccurred())

						By("checking that nothing unexpected changed on the resource")
						h := newHost[T]()
						Expect(k8sClient.Get(ctx, req.NamespacedName, h)).To(Succeed())
						Expect(getSpec(h)).To(Equal(getSpec(oh)))
						Expect(getStatus(h)).To(Equal(getStatus(oh)))
					})
				})
			})
		})

		When("finalizing a resource", Ordered, func() {
			var req ctrl.Request

			BeforeEach(func(ctx context.Context) {
				host = newFinalizingResource[T](finalizer)
				req = ctrl.Request{NamespacedName: client.ObjectKeyFromObject(host)}
				Expect(k8sClient.Create(ctx, host)).To(Succeed())
			})

			AfterEach(func(ctx context.Context) {
				// ensure the host is gone
				Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(host), host)).To(
					Or(Succeed(), MatchError(kerrors.IsNotFound, "IsNotFound")))
				Expect(k8sClient.Delete(ctx, host)).To(
					Or(Succeed(), MatchError(kerrors.IsNotFound, "IsNotFound")))
				host.SetFinalizers([]string{})
				Expect(k8sClient.Update(ctx, host)).To(
					Or(Succeed(), MatchError(kerrors.IsNotFound, "IsNotFound")))
				Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(host), host)).To(
					MatchError(kerrors.IsNotFound, "IsNotFound"))
			})

			It("propagates any error raised while building the client", func(ctx context.Context) {
				Expect(k8sClient.Delete(ctx, host)).To(Succeed())
				req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(host)}
				expectedErr := errors.New("my err")
				//nolint:unparam // Interface compliance requires returning both values
				vmClientBuilderOverwrite = func(
					_ context.Context,
					_ client.Client,
					_, _ string,
					_ maykonfluxcidevv1alpha1.HostCoreSpec,
				) (Client[*vm], error) {
					return nil, expectedErr
				}
				oh := newHost[T]()
				Expect(k8sClient.Get(ctx, req.NamespacedName, oh)).To(Succeed())

				vmClient.EXPECT().DeleteInstance(ctx).Times(0)
				vmClient.EXPECT().CreateInstance(ctx).Times(0)
				vmClient.EXPECT().GetExternalIPs(ctx).Times(0)

				By("reconciling the initialized resource")
				res, err := reconciler.Reconcile(ctx, req)
				Expect(res).To(BeZero())
				Expect(err).To(MatchError(expectedErr))

				By("checking that nothing changed on the resource")
				h := newHost[T]()
				Expect(k8sClient.Get(ctx, req.NamespacedName, h)).To(Succeed())
				Expect(h).To(Equal(oh))
			})

			It("propagates any error raised while deleting the VM", func(ctx context.Context) {
				Expect(k8sClient.Delete(ctx, host)).To(Succeed())
				expectedErr := errors.New("my err")

				oh := newHost[T]()
				Expect(k8sClient.Get(ctx, req.NamespacedName, oh)).To(Succeed())

				vmClient.EXPECT().DeleteInstance(ctx).Times(1).Return(nil, false, expectedErr)
				vmClient.EXPECT().GetExternalIPs(ctx).Times(0)
				vmClient.EXPECT().CreateInstance(ctx).Times(0)

				By("reconciling the initialized resource")
				res, err := reconciler.Reconcile(ctx, req)
				Expect(res).To(BeZero())
				Expect(err).To(MatchError(expectedErr))

				By("checking that nothing unexpected changed on the resource")
				h := newHost[T]()
				Expect(k8sClient.Get(ctx, req.NamespacedName, h)).To(Succeed())
				Expect(getSpec(h)).To(Equal(getSpec(oh)))
				Expect(getStatus(h)).To(Equal(getStatus(oh)))
			})

			It("retries if the VM is not gone yet", func(ctx context.Context) {
				Expect(k8sClient.Delete(ctx, host)).To(Succeed())
				oh := newHost[T]()
				Expect(k8sClient.Get(ctx, req.NamespacedName, oh)).To(Succeed())

				vmClient.EXPECT().DeleteInstance(ctx).Times(1).Return(nil, false, nil)
				vmClient.EXPECT().GetExternalIPs(ctx).Times(0)
				vmClient.EXPECT().CreateInstance(ctx).Times(0)

				By("reconciling the initialized resource")
				res, err := reconciler.Reconcile(ctx, req)
				Expect(res.RequeueAfter).To(Equal(1 * time.Minute))
				Expect(err).NotTo(HaveOccurred())

				By("checking that nothing unexpected changed on the resource")
				h := newHost[T]()
				Expect(k8sClient.Get(ctx, req.NamespacedName, h)).To(Succeed())
				Expect(getSpec(h)).To(Equal(getSpec(oh)))
				Expect(getStatus(h)).To(Equal(getStatus(oh)))
			})

			It("removes the finalizer if the VM is gone", func(ctx context.Context) {
				Expect(k8sClient.Delete(ctx, host)).To(Succeed())
				oh := newHost[T]()
				Expect(k8sClient.Get(ctx, req.NamespacedName, oh)).To(Succeed())

				vmClient.EXPECT().DeleteInstance(ctx).Times(1).Return(nil, true, nil)
				vmClient.EXPECT().GetExternalIPs(ctx).Times(0)
				vmClient.EXPECT().CreateInstance(ctx).Times(0)

				By("reconciling the initialized resource")
				res, err := reconciler.Reconcile(ctx, req)
				Expect(res).To(BeZero())
				Expect(err).NotTo(HaveOccurred())

				By("checking that the resource is gone")
				h := newHost[T]()
				Expect(k8sClient.Get(ctx, req.NamespacedName, h)).To(MatchError(kerrors.IsNotFound, "IsNotFound"))
			})

			It("does nothing if both the VM and the finalizer are gone", func(ctx context.Context) {
				Expect(k8sClient.Get(ctx, req.NamespacedName, host)).To(Succeed(), req)
				controllerutil.AddFinalizer(host, "test/hold")
				controllerutil.RemoveFinalizer(host, finalizer)
				Expect(k8sClient.Update(ctx, host)).To(Succeed())
				Expect(k8sClient.Delete(ctx, host)).To(Succeed())

				oh := newHost[T]()
				Expect(k8sClient.Get(ctx, req.NamespacedName, oh)).To(Succeed())

				vmClient.EXPECT().DeleteInstance(ctx).Times(1).Return(nil, true, nil)
				vmClient.EXPECT().GetExternalIPs(ctx).Times(0)
				vmClient.EXPECT().CreateInstance(ctx).Times(0)

				By("reconciling the initialized resource")
				res, err := reconciler.Reconcile(ctx, req)
				Expect(res).To(BeZero())
				Expect(err).NotTo(HaveOccurred())

				By("checking that nothing unexpected changed on the resource")
				h := newHost[T]()
				Expect(k8sClient.Get(ctx, req.NamespacedName, h)).To(Succeed())
				Expect(getSpec(h)).To(Equal(getSpec(oh)))
				Expect(getStatus(h)).To(Equal(getStatus(oh)))
			})
		})
	})
}

func newInitResource[T GenericHost]() T {
	var zero T
	switch any(zero).(type) {
	case *maykonfluxcidevv1alpha1.StaticHost:
		return any(newInitStaticHost()).(T)
	case *maykonfluxcidevv1alpha1.DynamicHost:
		return any(newInitDynamicHost()).(T)
	default:
		panic("unexpected type")
	}
}

func newInitStaticHost() *maykonfluxcidevv1alpha1.StaticHost {
	return &maykonfluxcidevv1alpha1.StaticHost{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "default",
			Name:      "static-host-init",
		},
		Spec: maykonfluxcidevv1alpha1.StaticHostSpec{
			HostCoreSpec: maykonfluxcidevv1alpha1.HostCoreSpec{
				Flavor: "my-flavor",
				Status: "Pending",
			},
			Runners: maykonfluxcidevv1alpha1.HostSpecRunners{
				Resources: corev1.ResourceList{
					"my-resource": *resource.NewQuantity(1, resource.DecimalSI),
				},
			},
		},
	}
}

func newInitDynamicHost() *maykonfluxcidevv1alpha1.DynamicHost {
	return &maykonfluxcidevv1alpha1.DynamicHost{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "default",
			Name:      "dynamic-host-init",
		},
		Spec: maykonfluxcidevv1alpha1.DynamicHostSpec{
			HostCoreSpec: maykonfluxcidevv1alpha1.HostCoreSpec{
				Flavor: "my-flavor",
				Status: "Pending",
			},
			Runner: maykonfluxcidevv1alpha1.HostSpecRunner{
				Resources: corev1.ResourceList{
					"my-resource": *resource.NewQuantity(1, resource.DecimalSI),
				},
			},
		},
	}
}

func newFinalizingResource[T GenericHost](finalizer string) T {
	var zero T
	switch any(zero).(type) {
	case *maykonfluxcidevv1alpha1.StaticHost:
		return any(newFinalizingStaticHost(finalizer)).(T)
	case *maykonfluxcidevv1alpha1.DynamicHost:
		return any(newFinalizingDynamicHost(finalizer)).(T)
	default:
		panic("unexpected type")
	}
}

func newFinalizingStaticHost(finalizer string) *maykonfluxcidevv1alpha1.StaticHost {
	return &maykonfluxcidevv1alpha1.StaticHost{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:  "default",
			Name:       "static-host-finalize",
			Finalizers: []string{finalizer},
		},
		Spec: maykonfluxcidevv1alpha1.StaticHostSpec{
			HostCoreSpec: maykonfluxcidevv1alpha1.HostCoreSpec{
				Flavor: "my-flavor",
				Status: "Pending",
			},
			Runners: maykonfluxcidevv1alpha1.HostSpecRunners{
				Resources: corev1.ResourceList{
					"my-resource": *resource.NewQuantity(1, resource.DecimalSI),
				},
			},
		},
	}

}

func newFinalizingDynamicHost(finalizer string) *maykonfluxcidevv1alpha1.DynamicHost {
	return &maykonfluxcidevv1alpha1.DynamicHost{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:  "default",
			Name:       "dynamic-host-finalize",
			Finalizers: []string{finalizer},
		},
		Spec: maykonfluxcidevv1alpha1.DynamicHostSpec{
			HostCoreSpec: maykonfluxcidevv1alpha1.HostCoreSpec{
				Flavor: "my-flavor",
				Status: "Pending",
			},
			Runner: maykonfluxcidevv1alpha1.HostSpecRunner{
				Resources: corev1.ResourceList{
					"my-resource": *resource.NewQuantity(1, resource.DecimalSI),
				},
			},
		},
	}
}

func getStatus[T GenericHost](t T) any {
	switch v := any(t).(type) {
	case *maykonfluxcidevv1alpha1.StaticHost:
		return v.Status
	case *maykonfluxcidevv1alpha1.DynamicHost:
		return v.Status
	default:
		panic("unexpected type")
	}
}

func getSpec[T GenericHost](t T) any {
	switch v := any(t).(type) {
	case *maykonfluxcidevv1alpha1.StaticHost:
		return v.Spec
	case *maykonfluxcidevv1alpha1.DynamicHost:
		return v.Spec
	default:
		panic("unexpected type")
	}
}

func getState[T GenericHost](t T) *maykonfluxcidevv1alpha1.HostActualState {
	return t.GetHostCommonStatus().State
}

func setRequestedStatus[T GenericHost](t T, state maykonfluxcidevv1alpha1.HostRequestedStatus) {
	switch v := any(t).(type) {
	case *maykonfluxcidevv1alpha1.StaticHost:
		v.Spec.Status = state
	case *maykonfluxcidevv1alpha1.DynamicHost:
		v.Spec.Status = state
	default:
		panic("unexpected type")
	}
}

func setActualState[T GenericHost](t T, state *maykonfluxcidevv1alpha1.HostActualState) {
	hs := t.GetHostCommonStatus()
	hs.State = state
	t.SetHostCommonStatus(hs)
}

func getExternalAddresses[T GenericHost](t T) []string {
	return t.GetHostCommonStatus().ExternalAddresses
}

func setExternalAddresses[T GenericHost](t T, addrs ...string) {
	hs := t.GetHostCommonStatus()
	hs.ExternalAddresses = addrs
	t.SetHostCommonStatus(hs)
}
