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

package claim

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	maykonfluxcidevv1alpha1 "github.com/konflux-ci/may/api/v1alpha1"
)

func claimedCondition(status metav1.ConditionStatus, reason string) metav1.Condition {
	return metav1.Condition{
		Type:   ConditionTypeClaimed,
		Status: status,
		Reason: reason,
	}
}

func claimWithConditions(conditions ...metav1.Condition) maykonfluxcidevv1alpha1.Claim {
	return maykonfluxcidevv1alpha1.Claim{
		Status: maykonfluxcidevv1alpha1.ClaimStatus{
			Conditions: conditions,
		},
	}
}

var _ = Describe("IsClaimed", func() {
	DescribeTable("reports whether the Claimed condition is true",
		func(c maykonfluxcidevv1alpha1.Claim, expected bool) {
			Expect(IsClaimed(c)).Should(Equal(expected))
		},
		Entry("Claimed is true", claimWithConditions(claimedCondition(metav1.ConditionTrue, ConditionReasonScheduled)), true),
		Entry("Claimed is false", claimWithConditions(claimedCondition(metav1.ConditionFalse, ConditionReasonPending)), false),
		Entry("Claimed is unknown", claimWithConditions(claimedCondition(metav1.ConditionUnknown, ConditionReasonPending)), false),
		Entry("Claimed is absent", claimWithConditions(), false),
		Entry("another condition is true", claimWithConditions(metav1.Condition{
			Type:   "Other",
			Status: metav1.ConditionTrue,
			Reason: "Other",
		}), false),
	)
})

var _ = Describe("IsNotClaimedWithReason", func() {
	DescribeTable("reports whether the Claimed condition is false with the given reason",
		func(c maykonfluxcidevv1alpha1.Claim, reason string, expected bool) {
			Expect(IsNotClaimedWithReason(c, reason)).Should(Equal(expected))
		},
		Entry("false with the requested reason",
			claimWithConditions(claimedCondition(metav1.ConditionFalse, ConditionReasonPending)),
			ConditionReasonPending, true),
		Entry("false with another reason",
			claimWithConditions(claimedCondition(metav1.ConditionFalse, ConditionReasonUnclaimable)),
			ConditionReasonPending, false),
		Entry("true with the requested reason",
			claimWithConditions(claimedCondition(metav1.ConditionTrue, ConditionReasonScheduled)),
			ConditionReasonScheduled, false),
		Entry("unknown with the requested reason",
			claimWithConditions(claimedCondition(metav1.ConditionUnknown, ConditionReasonPending)),
			ConditionReasonPending, false),
		Entry("condition absent", claimWithConditions(), ConditionReasonPending, false),
	)
})

var _ = Describe("IsPending", func() {
	DescribeTable("reports whether the Claim is pending",
		func(c maykonfluxcidevv1alpha1.Claim, expected bool) {
			Expect(IsPending(c)).Should(Equal(expected))
		},
		Entry("Claimed is false with reason Pending",
			claimWithConditions(claimedCondition(metav1.ConditionFalse, ConditionReasonPending)), true),
		Entry("Claimed is false with reason Unclaimable",
			claimWithConditions(claimedCondition(metav1.ConditionFalse, ConditionReasonUnclaimable)), false),
		Entry("Claimed is true",
			claimWithConditions(claimedCondition(metav1.ConditionTrue, ConditionReasonScheduled)), false),
		Entry("Claimed is absent", claimWithConditions(), false),
	)
})

var _ = Describe("IsUnclaimable", func() {
	DescribeTable("reports whether the Claim is unclaimable",
		func(c maykonfluxcidevv1alpha1.Claim, expected bool) {
			Expect(IsUnclaimable(c)).Should(Equal(expected))
		},
		Entry("Claimed is false with reason Unclaimable",
			claimWithConditions(claimedCondition(metav1.ConditionFalse, ConditionReasonUnclaimable)), true),
		Entry("Claimed is false with reason Pending",
			claimWithConditions(claimedCondition(metav1.ConditionFalse, ConditionReasonPending)), false),
		Entry("Claimed is true",
			claimWithConditions(claimedCondition(metav1.ConditionTrue, ConditionReasonScheduled)), false),
		Entry("Claimed is absent", claimWithConditions(), false),
	)
})

var _ = Describe("ClaimedConditionReason", func() {
	DescribeTable("returns the reason of the Claimed condition",
		func(c maykonfluxcidevv1alpha1.Claim, expected string) {
			Expect(ClaimedConditionReason(c)).Should(Equal(expected))
		},
		Entry("Claimed is scheduled",
			claimWithConditions(claimedCondition(metav1.ConditionTrue, ConditionReasonScheduled)), ConditionReasonScheduled),
		Entry("Claimed is pending",
			claimWithConditions(claimedCondition(metav1.ConditionFalse, ConditionReasonPending)), ConditionReasonPending),
		Entry("Claimed is unclaimable",
			claimWithConditions(claimedCondition(metav1.ConditionFalse, ConditionReasonUnclaimable)), ConditionReasonUnclaimable),
		Entry("Claimed is absent", claimWithConditions(), ""),
		Entry("Claimed has an empty reason",
			claimWithConditions(claimedCondition(metav1.ConditionFalse, "")), ""),
	)
})

var _ = Describe("SetClaimed", func() {
	When("the Claim has no Claimed condition", func() {
		It("should add a true condition with reason Scheduled and report the change", func() {
			c := claimWithConditions()

			Expect(SetClaimed(&c)).Should(BeTrue())
			Expect(c.Status.Conditions).Should(HaveLen(1))
			Expect(c.Status.Conditions[0].Type).Should(Equal(ConditionTypeClaimed))
			Expect(c.Status.Conditions[0].Status).Should(Equal(metav1.ConditionTrue))
			Expect(c.Status.Conditions[0].Reason).Should(Equal(ConditionReasonScheduled))
		})
	})

	When("the Claim is already claimed", func() {
		It("should report no change and keep a single condition", func() {
			c := claimWithConditions()
			Expect(SetClaimed(&c)).Should(BeTrue())

			Expect(SetClaimed(&c)).Should(BeFalse())
			Expect(c.Status.Conditions).Should(HaveLen(1))
		})
	})

	When("the Claim is pending", func() {
		It("should replace the pending condition", func() {
			c := claimWithConditions()
			Expect(SetToSchedule(&c)).Should(BeTrue())

			Expect(SetClaimed(&c)).Should(BeTrue())
			Expect(c.Status.Conditions).Should(HaveLen(1))
			Expect(c.Status.Conditions[0].Status).Should(Equal(metav1.ConditionTrue))
			Expect(c.Status.Conditions[0].Reason).Should(Equal(ConditionReasonScheduled))
		})
	})
})

var _ = Describe("SetToSchedule", func() {
	When("the Claim has no Claimed condition", func() {
		It("should add a false condition with reason Pending", func() {
			c := claimWithConditions()

			Expect(SetToSchedule(&c)).Should(BeTrue())
			Expect(c.Status.Conditions).Should(HaveLen(1))
			Expect(c.Status.Conditions[0].Type).Should(Equal(ConditionTypeClaimed))
			Expect(c.Status.Conditions[0].Status).Should(Equal(metav1.ConditionFalse))
			Expect(c.Status.Conditions[0].Reason).Should(Equal(ConditionReasonPending))
		})
	})

	When("the Claim is already pending", func() {
		It("should report no change", func() {
			c := claimWithConditions()
			Expect(SetToSchedule(&c)).Should(BeTrue())

			Expect(SetToSchedule(&c)).Should(BeFalse())
			Expect(c.Status.Conditions).Should(HaveLen(1))
		})
	})
})

var _ = Describe("SetNotClaimed", func() {
	When("the Claim has no Claimed condition", func() {
		It("should add a false condition with the given reason and message", func() {
			c := claimWithConditions()

			Expect(SetNotClaimed(&c, ConditionReasonUnclaimable, "no matching runner")).Should(BeTrue())
			Expect(c.Status.Conditions).Should(HaveLen(1))
			Expect(c.Status.Conditions[0].Type).Should(Equal(ConditionTypeClaimed))
			Expect(c.Status.Conditions[0].Status).Should(Equal(metav1.ConditionFalse))
			Expect(c.Status.Conditions[0].Reason).Should(Equal(ConditionReasonUnclaimable))
			Expect(c.Status.Conditions[0].Message).Should(Equal("no matching runner"))
		})
	})

	When("the Claimed condition has a different reason", func() {
		It("should replace the condition", func() {
			c := claimWithConditions()
			Expect(SetToSchedule(&c)).Should(BeTrue())

			Expect(SetNotClaimed(&c, ConditionReasonUnclaimable, "no matching runner")).Should(BeTrue())
			Expect(c.Status.Conditions).Should(HaveLen(1))
			Expect(c.Status.Conditions[0].Reason).Should(Equal(ConditionReasonUnclaimable))
		})
	})

	When("the Claimed condition already matches", func() {
		It("should report no change", func() {
			c := claimWithConditions()
			Expect(SetNotClaimed(&c, ConditionReasonUnclaimable, "no matching runner")).Should(BeTrue())

			Expect(SetNotClaimed(&c, ConditionReasonUnclaimable, "no matching runner")).Should(BeFalse())
			Expect(c.Status.Conditions).Should(HaveLen(1))
		})
	})
})
