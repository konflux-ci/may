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

package ec2

import (
	"errors"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("InstanceNotFoundError", func() {
	It("formats a nil receiver without panicking", func() {
		Expect((*InstanceNotFoundError)(nil).Error()).Should(Equal("EC2 instance not found"))
		Expect((*InstanceNotFoundError)(nil).Unwrap()).Should(Succeed())
	})

	It("identifies a wrapped InstanceNotFoundError", func() {
		inner := errors.New("aws gone")
		err := fmt.Errorf("DescribeInstances: %w", &InstanceNotFoundError{InstanceID: "i-x", Err: inner})
		Expect(IsInstanceNotFoundError(err)).Should(BeTrue())
		Expect(err).Should(MatchError(inner))
		Expect(IsInstanceNotFoundError(errors.New("other"))).Should(BeFalse())
	})
})

var _ = Describe("InstanceNotRunningError", func() {
	It("formats a nil receiver without panicking", func() {
		Expect((*InstanceNotRunningError)(nil).Error()).Should(Equal("EC2 instance is not running"))
	})

	It("identifies a wrapped InstanceNotRunningError", func() {
		err := fmt.Errorf("lookup: %w", &InstanceNotRunningError{
			InstanceID: "i-x",
			State:      types.InstanceStateNameTerminated,
		})
		Expect(IsInstanceNotRunningError(err)).Should(BeTrue())
		Expect(err).Should(MatchError(ContainSubstring("terminated")))
		Expect(IsInstanceNotRunningError(errors.New("other"))).Should(BeFalse())
	})
})
