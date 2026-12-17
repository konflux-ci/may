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

var _ = Describe("ClientDelete", func() {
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
		Expect(c.DeleteInstance(ctx)).Error().To(MatchError(expectedErr))
	})

	It("returns true if no matching resource to delete is found", func(ctx context.Context) {
		piClient.EXPECT().GetAll().
			Times(1).
			Return(&models.PVMInstances{
				PvmInstances: []*models.PVMInstanceReference{
					{ServerName: new("not-matched")},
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
		m, ok, err := c.DeleteInstance(ctx)
		Expect(m).To(BeNil())
		Expect(ok).To(BeTrue())
		Expect(err).NotTo(HaveOccurred())
	})

	It("returns false if the resource to delete is already in the DELETING state", func(ctx context.Context) {
		expectedModel := &models.PVMInstances{
			PvmInstances: []*models.PVMInstanceReference{
				{
					ServerName: new("my-host"),
					Status:     new("DELETING"),
				},
			},
		}
		piClient.EXPECT().GetAll().
			Times(1).
			Return(expectedModel, nil)
		piClient.EXPECT().Delete(gomock.Any()).Times(0)

		c := ppcClient{
			piClient:  piClient,
			name:      "my-host",
			namespace: "my-ns",
			hostSpec: maykonfluxcidevv1alpha1.HostCoreSpec{
				CloudProviderData: map[string]string{},
			},
		}
		m, ok, err := c.DeleteInstance(ctx)
		Expect(m).To(Equal(expectedModel.PvmInstances[0]))
		Expect(ok).To(BeFalse())
		Expect(err).NotTo(HaveOccurred())
	})

	It("returns false if resource is found and not already in DELETING state", func(ctx context.Context) {
		expectedModel := &models.PVMInstances{
			PvmInstances: []*models.PVMInstanceReference{
				{
					PvmInstanceID: new("instance-id"),
					ServerName:    new("my-host"),
				},
			},
		}
		piClient.EXPECT().GetAll().
			Times(1).
			Return(expectedModel, nil)
		piClient.EXPECT().Delete(*expectedModel.PvmInstances[0].PvmInstanceID).Times(1)

		c := ppcClient{
			piClient:  piClient,
			name:      "my-host",
			namespace: "my-ns",
			hostSpec: maykonfluxcidevv1alpha1.HostCoreSpec{
				CloudProviderData: map[string]string{},
			},
		}
		m, ok, err := c.DeleteInstance(ctx)
		Expect(m).To(Equal(expectedModel.PvmInstances[0]))
		Expect(ok).To(BeFalse())
		Expect(err).NotTo(HaveOccurred())
	})
})
