//go:build e2e_aws
// +build e2e_aws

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

package e2e

import (
	"context"
	"os"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsec2 "github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	mayv1alpha1 "github.com/konflux-ci/may/api/v1alpha1"
	awsclient "github.com/konflux-ci/may/drivers/aws/internal/client"
	internalconfig "github.com/konflux-ci/may/drivers/aws/internal/config"
	"github.com/konflux-ci/may/drivers/aws/internal/ec2"
)

// The StaticHost reconciler does not call EC2 yet. This spec uses the same
// client the reconciler will call, with the short-lived credentials the
// GitHub OIDC action exported into this process.
var _ = Describe("EC2 client", func() {
	When("CI placement settings are present", func() {
		It("should launch an instance and observe an address", func(ctx SpecContext) {
			if reason := ec2LaunchSkipReason(); reason != "" {
				Skip(reason)
			}

			host := &mayv1alpha1.StaticHost{
				ObjectMeta: metav1.ObjectMeta{
					Name: "ci-ec2",
					Annotations: map[string]string{
						internalconfig.AnnotationRegion:          os.Getenv(envEC2Region),
						internalconfig.AnnotationAmi:             os.Getenv(envEC2AMI),
						internalconfig.AnnotationInstanceType:    os.Getenv(envEC2InstanceType),
						internalconfig.AnnotationSubnetId:        os.Getenv(envEC2SubnetID),
						internalconfig.AnnotationSecurityGroupId: os.Getenv(envEC2SecurityGroup),
					},
				},
			}
			cfg, err := internalconfig.GetStaticAWSConfiguration(ctx, host)
			Expect(err).ShouldNot(HaveOccurred())

			sdkClient, err := awsclient.NewStaticEC2Client(ctx, host)
			Expect(err).ShouldNot(HaveOccurred())
			client := ec2.NewClient(sdkClient)

			instanceID, err := client.LaunchInstance(ctx, cfg)
			Expect(err).ShouldNot(HaveOccurred())
			Expect(instanceID).ShouldNot(BeEmpty())

			DeferCleanup(func(cleanupCtx SpecContext) {
				Expect(client.TerminateInstance(cleanupCtx, instanceID)).ShouldNot(HaveOccurred())
			}, NodeTimeout(3*time.Minute))

			_, err = sdkClient.CreateTags(ctx, &awsec2.CreateTagsInput{
				Resources: []string{instanceID},
				Tags: []types.Tag{
					{
						Key:   aws.String(ec2NameTagKey),
						Value: aws.String(ec2InstanceName()),
					},
					{
						Key:   aws.String(ec2CIRunTagKey),
						Value: aws.String(ec2RunID()),
					},
				},
			})
			Expect(err).ShouldNot(HaveOccurred())

			Eventually(func(g Gomega) {
				callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
				defer cancel()
				details, err := client.DescribeInstance(callCtx, instanceID, false)
				g.Expect(err).ShouldNot(HaveOccurred())
				g.Expect(details.State).Should(Equal(types.InstanceStateNameRunning))
				g.Expect(details.Address).ShouldNot(BeEmpty())
			}).WithContext(ctx).WithTimeout(5 * time.Minute).Should(Succeed())
		}, SpecTimeout(8*time.Minute))
	})
})
