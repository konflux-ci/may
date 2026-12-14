package generic

import (
	"context"
	"errors"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.uber.org/mock/gomock"

	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	maykonfluxcidevv1alpha1 "github.com/konflux-ci/may/api/v1alpha1"
	"github.com/konflux-ci/may/pkg/driver/conn"
	"github.com/konflux-ci/may/pkg/driver/generic/mocks"
)

var _ = Describe("GenericHostHealthcheckerController", func() {
	GenericHostHealthcheckerContext[*maykonfluxcidevv1alpha1.StaticHost]("StaticHost")
	GenericHostHealthcheckerContext[*maykonfluxcidevv1alpha1.DynamicHost]("DynamicHost")
})

func GenericHostHealthcheckerContext[T GenericHost](name string) {
	Context(name, func() {
		var pinger *mocks.MockPinger
		var reconciler Reconciler
		var host T

		BeforeEach(func(ctx context.Context) {
			ctrl := gomock.NewController(GinkgoT())

			pinger = mocks.NewMockPinger(ctrl)
			reconciler = NewGenericHostHealthcheckerReconciler[T](
				k8sClient,
				scheme.Scheme,
				"generichost-healthcheker",
				labels.Set{},
				func(h maykonfluxcidevv1alpha1.HostCoreSpec) conn.Pinger {
					return pinger
				},
			)

			host = newInitResource[T]()
			host.SetName("healthcheck-test")
			Expect(k8sClient.Create(ctx, host)).To(Succeed())
		})

		AfterEach(func(ctx context.Context) {
			Expect(k8sClient.Delete(ctx, host)).To(Succeed())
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

		It("sets status to Ready if all pings are ponged", func(ctx context.Context) {
			ip1, ip2 := "10.0.0.1", "10.0.0.2"
			setExternalAddresses(host, ip1, ip2)
			Expect(k8sClient.Status().Update(ctx, host)).To(Succeed())

			pinger.EXPECT().Ping(gomock.Cond(contextWith5SecondsDeadlineMatcher), ip1, "22").Times(1)
			pinger.EXPECT().Ping(gomock.Cond(contextWith5SecondsDeadlineMatcher), ip2, "22").Times(1)

			By("reconciling the host")
			req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(host)}
			res, err := reconciler.Reconcile(ctx, req)
			Expect(res.RequeueAfter).To(Equal(time.Minute))
			Expect(err).NotTo(HaveOccurred())

			By("checking that the state is set to Ready")
			h := newHost[T]()
			Expect(k8sClient.Get(ctx, req.NamespacedName, h)).To(Succeed())
			hs := h.GetHostCommonStatus()
			Expect(hs.Heartbeat.LastHeartbeatTime.Time).To(BeTemporally("<", time.Now(), 2*time.Second))
			Expect(*hs.State).To(Equal(maykonfluxcidevv1alpha1.HostActualStateReady))
		})

		It("sets status to Ready if at least one ping is ponged", func(ctx context.Context) {
			ip1, ip2 := "10.0.0.1", "10.0.0.2"
			setExternalAddresses(host, ip1, ip2)
			Expect(k8sClient.Status().Update(ctx, host)).To(Succeed())

			pinger.EXPECT().Ping(gomock.Cond(contextWith5SecondsDeadlineMatcher), ip1, "22").
				Times(1)
			pinger.EXPECT().Ping(gomock.Cond(contextWith5SecondsDeadlineMatcher), ip2, "22").
				Times(1).Return(ip2, errors.New("err pinging"))

			By("reconciling the host")
			req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(host)}
			res, err := reconciler.Reconcile(ctx, req)
			Expect(res.RequeueAfter).To(Equal(time.Minute))
			Expect(err).NotTo(HaveOccurred())

			By("checking that the state is set to Ready")
			h := newHost[T]()
			Expect(k8sClient.Get(ctx, req.NamespacedName, h)).To(Succeed())
			hs := h.GetHostCommonStatus()
			Expect(hs.Heartbeat.LastHeartbeatTime.Time).To(BeTemporally("<", time.Now(), 2*time.Second))
			Expect(*hs.State).To(Equal(maykonfluxcidevv1alpha1.HostActualStateReady))
		})

		//nolint:dupl // this is an ordered suite. The state is changed by this step.
		It("sets status to NotReady if host was Ready and no pings ponged", func(ctx context.Context) {
			ip1, ip2 := "10.0.0.1", "10.0.0.2"
			setExternalAddresses(host, ip1, ip2)
			setActualState(host, new(maykonfluxcidevv1alpha1.HostActualStateReady))
			Expect(k8sClient.Status().Update(ctx, host)).To(Succeed())

			pinger.EXPECT().Ping(gomock.Cond(contextWith5SecondsDeadlineMatcher), ip1, "22").
				Times(1).Return(ip1, errors.New("err pinging"))
			pinger.EXPECT().Ping(gomock.Cond(contextWith5SecondsDeadlineMatcher), ip2, "22").
				Times(1).Return(ip2, errors.New("err pinging"))

			By("reconciling the host")
			req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(host)}
			res, err := reconciler.Reconcile(ctx, req)
			Expect(res.RequeueAfter).To(Equal(time.Minute))
			Expect(err).NotTo(HaveOccurred())

			By("checking that the state is set to NotReady")
			h := newHost[T]()
			Expect(k8sClient.Get(ctx, req.NamespacedName, h)).To(Succeed())
			hs := h.GetHostCommonStatus()
			Expect(hs.Heartbeat.LastHeartbeatTime.Time).To(BeTemporally("<", time.Now(), 2*time.Second))
			Expect(*hs.State).To(Equal(maykonfluxcidevv1alpha1.HostActualStateNotReady))
		})

		//nolint:dupl // this is an ordered suite. The state is changed by the previous step.
		It("keep status Pending if no pings ponged", func(ctx context.Context) {
			ip1, ip2 := "10.0.0.1", "10.0.0.2"
			setExternalAddresses(host, ip1, ip2)
			setActualState(host, new(maykonfluxcidevv1alpha1.HostActualStatePending))
			Expect(k8sClient.Status().Update(ctx, host)).To(Succeed())

			pinger.EXPECT().Ping(gomock.Cond(contextWith5SecondsDeadlineMatcher), ip1, "22").
				Times(1).Return(ip1, errors.New("err pinging"))
			pinger.EXPECT().Ping(gomock.Cond(contextWith5SecondsDeadlineMatcher), ip2, "22").
				Times(1).Return(ip2, errors.New("err pinging"))

			By("reconciling the host")
			req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(host)}
			res, err := reconciler.Reconcile(ctx, req)
			Expect(res.RequeueAfter).To(Equal(time.Minute))
			Expect(err).NotTo(HaveOccurred())

			By("checking that the state is set to NotReady")
			h := newHost[T]()
			Expect(k8sClient.Get(ctx, req.NamespacedName, h)).To(Succeed())
			hs := h.GetHostCommonStatus()
			Expect(hs.Heartbeat.LastHeartbeatTime.Time).To(BeTemporally("<", time.Now(), 2*time.Second))
			Expect(*hs.State).To(Equal(maykonfluxcidevv1alpha1.HostActualStatePending))
		})
	})
}

func contextWith5SecondsDeadlineMatcher(ctx context.Context) bool {
	t, ok := ctx.Deadline()
	d := time.Until(t)
	threshold := 5 * time.Second
	return ok && -threshold <= d && d <= threshold
}
