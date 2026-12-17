package ppc

import (
	"context"
	"errors"

	"github.com/IBM-Cloud/power-go-client/power/models"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.uber.org/mock/gomock"

	maykonfluxcidevv1alpha1 "github.com/konflux-ci/may/api/v1alpha1"
	"github.com/konflux-ci/may/drivers/ibm/internal/ppc/mocks"
)

var _ = Describe("ClientGet", func() {
	var piClient *mocks.MockPIInstanceClient

	BeforeEach(func() {
		ctrl := gomock.NewController(GinkgoT())
		piClient = mocks.NewMockPIInstanceClient(ctrl)
	})

	It("propagates GetAll's error", func(ctx context.Context) {
		expectedErr := errors.New("error")
		piClient.EXPECT().GetAll().Times(1).Return(nil, expectedErr)

		c := ppcClient{
			piClient:  piClient,
			name:      "my-host",
			namespace: "my-ns",
			hostSpec: maykonfluxcidevv1alpha1.HostCoreSpec{
				CloudProviderData: map[string]string{},
			},
		}
		ips, ok, err := c.GetExternalIPs(ctx)
		Expect(err).To(MatchError(expectedErr))
		Expect(ok).To(BeTrue())
		Expect(ips).To(BeNil())
	})

	DescribeTable("returns false if instance is not found", func(ctx context.Context, pvmInstances []*models.PVMInstanceReference) {
		piClient.EXPECT().GetAll().
			Times(1).
			Return(&models.PVMInstances{PvmInstances: pvmInstances}, nil)

		c := ppcClient{
			piClient:  piClient,
			name:      "my-host",
			namespace: "my-ns",
			hostSpec: maykonfluxcidevv1alpha1.HostCoreSpec{
				CloudProviderData: map[string]string{},
			},
		}
		ips, ok, err := c.GetExternalIPs(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(ok).To(BeFalse())
		Expect(ips).To(BeNil())
	},
		Entry("no instances", nil),
		Entry("not-matching result",
			[]*models.PVMInstanceReference{{ServerName: new("not-match")}}),
	)

	It("returns true and empty list if instance doesn't have ExternalIPs", func(ctx context.Context) {
		piClient.EXPECT().GetAll().
			Times(1).
			Return(&models.PVMInstances{
				PvmInstances: []*models.PVMInstanceReference{
					{ServerName: new("my-host")},
				},
			}, nil)

		c := ppcClient{
			piClient:  piClient,
			name:      "my-host",
			namespace: "my-ns",
			hostSpec: maykonfluxcidevv1alpha1.HostCoreSpec{
				CloudProviderData: map[string]string{},
			},
		}
		ips, ok, err := c.GetExternalIPs(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(ok).To(BeTrue())
		Expect(ips).To(BeEmpty())
	})

	It("returns instance's ExternalIPs", func(ctx context.Context) {
		expectedIP := "10.0.0.1"
		piClient.EXPECT().GetAll().
			Times(1).
			Return(&models.PVMInstances{
				PvmInstances: []*models.PVMInstanceReference{
					{
						ServerName: new("my-host"),
						Networks: []*models.PVMInstanceNetwork{
							{ExternalIP: expectedIP},
						},
					},
				},
			}, nil)

		c := ppcClient{
			piClient:  piClient,
			name:      "my-host",
			namespace: "my-ns",
			hostSpec: maykonfluxcidevv1alpha1.HostCoreSpec{
				CloudProviderData: map[string]string{},
			},
		}
		ips, ok, err := c.GetExternalIPs(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(ok).To(BeTrue())
		Expect(ips).To(Equal([]string{expectedIP}))
	})

	DescribeTable("only external addresses are collected",
		func(ctx context.Context, networks []*models.PVMInstanceNetwork, want []string, wantEmpty bool) {
			piClient.EXPECT().GetAll().Times(1).Return(&models.PVMInstances{
				PvmInstances: []*models.PVMInstanceReference{
					{ServerName: new("my-host"), Networks: networks},
				},
			}, nil)

			c := ppcClient{
				piClient:  piClient,
				name:      "my-host",
				namespace: "my-ns",
				hostSpec:  maykonfluxcidevv1alpha1.HostCoreSpec{CloudProviderData: map[string]string{}},
			}
			ips, ok, err := c.GetExternalIPs(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(ok).To(BeTrue())
			if wantEmpty {
				Expect(ips).To(BeEmpty())
				return
			}
			Expect(ips).To(ConsistOf(want))
		},
		Entry("all-private instance leaves no addresses",
			[]*models.PVMInstanceNetwork{{IPAddress: ""}}, nil, true),
		Entry("mixed public and private keeps only public",
			[]*models.PVMInstanceNetwork{{IPAddress: "10.9.0.3"}, {ExternalIP: "10.0.0.1"}}, []string{"10.0.0.1"}, false),
		Entry("nil network element is skipped",
			[]*models.PVMInstanceNetwork{nil, {ExternalIP: "10.0.0.1"}}, []string{"10.0.0.1"}, false),
		Entry("empty ExternalIP is not collected",
			[]*models.PVMInstanceNetwork{{IPAddress: "10.9.0.3", ExternalIP: ""}}, []string{}, false),
	)

	It("skips nil *PVMInstanceReference elements in the list", func(ctx context.Context) {
		piClient.EXPECT().GetAll().Times(1).Return(&models.PVMInstances{
			PvmInstances: []*models.PVMInstanceReference{
				nil,
				{ServerName: new("my-host"), Networks: []*models.PVMInstanceNetwork{{ExternalIP: "10.0.0.9"}}},
			},
		}, nil)

		c := ppcClient{
			piClient:  piClient,
			name:      "my-host",
			namespace: "my-ns",
			hostSpec:  maykonfluxcidevv1alpha1.HostCoreSpec{CloudProviderData: map[string]string{}},
		}
		ips, ok, err := c.GetExternalIPs(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(ok).To(BeTrue())
		Expect(ips).To(ConsistOf([]string{"10.0.0.9"}))
	})
})
