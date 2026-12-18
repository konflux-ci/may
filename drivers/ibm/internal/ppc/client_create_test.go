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

package ppc

import (
	"context"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"

	"github.com/IBM-Cloud/power-go-client/power/models"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.uber.org/mock/gomock"

	maykonfluxcidevv1alpha1 "github.com/konflux-ci/may/api/v1alpha1"
	"github.com/konflux-ci/may/drivers/ibm/internal/ppc/mocks"
)

var _ = Describe("ClientCreate", func() {
	var piClient *mocks.MockPIInstanceClient

	BeforeEach(func() {
		ctrl := gomock.NewController(GinkgoT())
		piClient = mocks.NewMockPIInstanceClient(ctrl)
	})

	Context("CreateInstance", func() {
		DescribeTable("forwards ParseFloat's ErrSyntax errors", func(ctx context.Context, data map[string]string) {
			piClient.EXPECT().Create(gomock.Any()).Times(0)

			c := ppcClient{
				piClient:  piClient,
				name:      "my-host",
				namespace: "my-ns",
				hostSpec: maykonfluxcidevv1alpha1.HostCoreSpec{
					CloudProviderData: data,
				},
			}
			Expect(c.CreateInstance(ctx)).To(MatchError(strconv.ErrSyntax))
		},
			Entry("nil map", nil),
			Entry("empty map", map[string]string{}),
			Entry("no memory", map[string]string{
				CloudProviderDataCores: "1",
			}),
		)

		It("forwards client's error", func(ctx context.Context) {
			expectedErr := errors.New("error")
			piClient.EXPECT().Create(gomock.Any()).Times(1).Return(nil, expectedErr)

			c := ppcClient{
				piClient:  piClient,
				name:      "my-host",
				namespace: "my-ns",
				hostSpec: maykonfluxcidevv1alpha1.HostCoreSpec{
					CloudProviderData: map[string]string{
						CloudProviderDataCores:      "1",
						CloudProviderDataMemory:     "1",
						CloudProviderDataImageId:    "image-id",
						CloudProviderDataNetworkIds: "1,2,3,4,10.0.0.1",
						CloudProviderDataTags:       "a,b,c,d",
						CloudProviderDataProcType:   "dedicated",
						CloudProviderDataKeyPair:    "key-pair",
						CloudProviderDataSysType:    "sysType",
						CloudProviderDataUserData:   "my-script",
					},
				},
			}
			Expect(c.CreateInstance(ctx)).Error().To(MatchError(expectedErr))
		})

		It("creates the Instance", func(ctx context.Context) {
			By("defining the expected client input")
			em := models.PVMInstanceCreate{
				ServerName:  new("my-host"),
				ImageID:     new("image-id"),
				Processors:  new(1.0),
				ProcType:    new("dedicated"),
				Memory:      new(1.0),
				NetworkIDs:  []string{"1", "2", "3", "4", "10.0.0.1"},
				KeyPairName: "key-pair",
				SysType:     "sysType",
				UserData:    base64.StdEncoding.EncodeToString([]byte("my-script")),
				UserTags:    []string{"a", "b", "c", "d"},
			}

			By("configuring the mocked client to check for the expected input")
			piClient.EXPECT().Create(gomock.Cond(func(am *models.PVMInstanceCreate) bool {
				ok, _ := Equal(*am).Match(em)
				return ok
			})).Times(1).Return(nil, nil)

			By("preparing the client and invoking the CreateInstance method")
			c := ppcClient{
				piClient:  piClient,
				name:      *em.ServerName,
				namespace: "my-ns",
				hostSpec: maykonfluxcidevv1alpha1.HostCoreSpec{
					CloudProviderData: map[string]string{
						CloudProviderDataCores:      "1",
						CloudProviderDataMemory:     "1",
						CloudProviderDataImageId:    "image-id",
						CloudProviderDataNetworkIds: "1,2,3,4,10.0.0.1",
						CloudProviderDataTags:       "a,b,c,d",
						CloudProviderDataProcType:   "dedicated",
						CloudProviderDataKeyPair:    "key-pair",
						CloudProviderDataSysType:    "sysType",
						CloudProviderDataUserData:   "my-script",
					},
				},
			}
			Expect(c.CreateInstance(ctx)).To(Succeed())
		})
	})

	Context("split", func() {
		It("returns nil on empty string", func() {
			Expect(split("")).To(BeNil())
		})

		It("returns splits", func() {
			s := "my,comma,separated,list"
			Expect(split(s)).To(Equal(strings.Split(s, ",")))
		})
	})
})
