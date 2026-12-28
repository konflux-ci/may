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

package hostclient

import (
	"context"
	"errors"

	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
	internalconfig "github.com/konflux-ci/may/drivers/aws/internal/config"
	internalec2 "github.com/konflux-ci/may/drivers/aws/internal/ec2"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

type mockInstanceAPI struct {
	launch    func(context.Context, internalconfig.AWSConfiguration, string) (string, error)
	describe  func(context.Context, string, bool) (internalec2.InstanceDetails, bool, error)
	terminate func(context.Context, string) error
}

func (m *mockInstanceAPI) LaunchInstance(ctx context.Context, cfg internalconfig.AWSConfiguration, clientToken string) (string, error) {
	return m.launch(ctx, cfg, clientToken)
}

func (m *mockInstanceAPI) DescribeInstanceByClientToken(ctx context.Context, clientToken string, strictPublicAddress bool) (internalec2.InstanceDetails, bool, error) {
	return m.describe(ctx, clientToken, strictPublicAddress)
}

func (m *mockInstanceAPI) TerminateInstance(ctx context.Context, instanceID string) error {
	return m.terminate(ctx, instanceID)
}

var testCfg = internalconfig.AWSConfiguration{
	Ami:          "ami-0123456789abcdef0",
	InstanceType: "m6a.large",
}

const testToken = "host-uid"

var _ = Describe("hostClient", func() {
	It("creates with the host UID as ClientToken", func(ctx context.Context) {
		var gotToken string
		c := newHostClient(&mockInstanceAPI{
			launch: func(_ context.Context, cfg internalconfig.AWSConfiguration, clientToken string) (string, error) {
				Expect(cfg).Should(Equal(testCfg))
				gotToken = clientToken
				return "i-abc", nil
			},
		}, testCfg, testToken)

		Expect(c.CreateInstance(ctx)).Should(Succeed())
		Expect(gotToken).Should(Equal(testToken))
	})

	It("reports not found when no instance matches the token", func(ctx context.Context) {
		c := newHostClient(&mockInstanceAPI{
			describe: func(context.Context, string, bool) (internalec2.InstanceDetails, bool, error) {
				return internalec2.InstanceDetails{}, false, nil
			},
		}, testCfg, testToken)

		addrs, found, err := c.GetExternalIPs(ctx)
		Expect(err).ShouldNot(HaveOccurred())
		Expect(found).Should(BeFalse())
		Expect(addrs).Should(BeNil())
	})

	It("returns the instance address when found", func(ctx context.Context) {
		c := newHostClient(&mockInstanceAPI{
			describe: func(_ context.Context, token string, strict bool) (internalec2.InstanceDetails, bool, error) {
				Expect(token).Should(Equal(testToken))
				Expect(strict).Should(BeFalse())
				return internalec2.InstanceDetails{Address: "203.0.113.10", State: types.InstanceStateNameRunning}, true, nil
			},
		}, testCfg, testToken)

		addrs, found, err := c.GetExternalIPs(ctx)
		Expect(err).ShouldNot(HaveOccurred())
		Expect(found).Should(BeTrue())
		Expect(addrs).Should(Equal([]string{"203.0.113.10"}))
	})

	It("errors when the instance is terminated", func(ctx context.Context) {
		c := newHostClient(&mockInstanceAPI{
			describe: func(context.Context, string, bool) (internalec2.InstanceDetails, bool, error) {
				return internalec2.InstanceDetails{
					InstanceID: "i-abc",
					State:      types.InstanceStateNameTerminated,
				}, true, nil
			},
		}, testCfg, testToken)

		addrs, found, err := c.GetExternalIPs(ctx)
		Expect(internalec2.IsInstanceNotRunningError(err)).Should(BeTrue())
		Expect(err).Should(MatchError(ContainSubstring("terminated")))
		Expect(found).Should(BeTrue())
		Expect(addrs).Should(BeNil())
	})

	It("returns found with no addresses while the instance has none yet", func(ctx context.Context) {
		c := newHostClient(&mockInstanceAPI{
			describe: func(context.Context, string, bool) (internalec2.InstanceDetails, bool, error) {
				return internalec2.InstanceDetails{State: types.InstanceStateNamePending}, true, nil
			},
		}, testCfg, testToken)

		addrs, found, err := c.GetExternalIPs(ctx)
		Expect(err).ShouldNot(HaveOccurred())
		Expect(found).Should(BeTrue())
		Expect(addrs).Should(BeNil())
	})

	It("treats a terminated instance as gone on delete", func(ctx context.Context) {
		c := newHostClient(&mockInstanceAPI{
			describe: func(context.Context, string, bool) (internalec2.InstanceDetails, bool, error) {
				return internalec2.InstanceDetails{
					InstanceID: "i-abc",
					State:      types.InstanceStateNameTerminated,
				}, true, nil
			},
			terminate: func(context.Context, string) error {
				Fail("should not terminate an already terminated instance")
				return nil
			},
		}, testCfg, testToken)

		_, gone, err := c.DeleteInstance(ctx)
		Expect(err).ShouldNot(HaveOccurred())
		Expect(gone).Should(BeTrue())
	})

	It("treats a missing instance as gone on delete", func(ctx context.Context) {
		c := newHostClient(&mockInstanceAPI{
			describe: func(context.Context, string, bool) (internalec2.InstanceDetails, bool, error) {
				return internalec2.InstanceDetails{}, false, nil
			},
		}, testCfg, testToken)

		_, gone, err := c.DeleteInstance(ctx)
		Expect(err).ShouldNot(HaveOccurred())
		Expect(gone).Should(BeTrue())
	})

	It("waits while the instance is shutting down", func(ctx context.Context) {
		c := newHostClient(&mockInstanceAPI{
			describe: func(context.Context, string, bool) (internalec2.InstanceDetails, bool, error) {
				return internalec2.InstanceDetails{
					InstanceID: "i-abc",
					State:      types.InstanceStateNameShuttingDown,
				}, true, nil
			},
			terminate: func(context.Context, string) error {
				Fail("should not terminate a shutting-down instance")
				return nil
			},
		}, testCfg, testToken)

		_, gone, err := c.DeleteInstance(ctx)
		Expect(err).ShouldNot(HaveOccurred())
		Expect(gone).Should(BeFalse())
	})

	It("requests termination when the instance is still present", func(ctx context.Context) {
		terminated := ""
		c := newHostClient(&mockInstanceAPI{
			describe: func(context.Context, string, bool) (internalec2.InstanceDetails, bool, error) {
				return internalec2.InstanceDetails{
					InstanceID: "i-abc",
					State:      types.InstanceStateNameRunning,
				}, true, nil
			},
			terminate: func(_ context.Context, instanceID string) error {
				terminated = instanceID
				return nil
			},
		}, testCfg, testToken)

		_, gone, err := c.DeleteInstance(ctx)
		Expect(err).ShouldNot(HaveOccurred())
		Expect(gone).Should(BeFalse())
		Expect(terminated).Should(Equal("i-abc"))
	})

	It("treats a not-found terminate as already gone", func(ctx context.Context) {
		c := newHostClient(&mockInstanceAPI{
			describe: func(context.Context, string, bool) (internalec2.InstanceDetails, bool, error) {
				return internalec2.InstanceDetails{InstanceID: "i-abc", State: types.InstanceStateNameRunning}, true, nil
			},
			terminate: func(context.Context, string) error {
				return &internalec2.InstanceNotFoundError{InstanceID: "i-abc"}
			},
		}, testCfg, testToken)

		_, gone, err := c.DeleteInstance(ctx)
		Expect(err).ShouldNot(HaveOccurred())
		Expect(gone).Should(BeTrue())
	})

	It("surfaces terminate errors", func(ctx context.Context) {
		expected := errors.New("terminate failed")
		c := newHostClient(&mockInstanceAPI{
			describe: func(context.Context, string, bool) (internalec2.InstanceDetails, bool, error) {
				return internalec2.InstanceDetails{InstanceID: "i-abc", State: types.InstanceStateNameRunning}, true, nil
			},
			terminate: func(context.Context, string) error {
				return expected
			},
		}, testCfg, testToken)

		_, gone, err := c.DeleteInstance(ctx)
		Expect(err).Should(MatchError(expected))
		Expect(gone).Should(BeFalse())
	})
})
