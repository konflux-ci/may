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

package runner

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	maykonfluxcidevv1alpha1 "github.com/konflux-ci/may/api/v1alpha1"
)

// tektonPipelineLabel is the label key Tekton puts on Pods. It is spelled out here, instead of using
// constants.PipelineLabel, so the tests fail if that constant ever drifts from the key the claimer propagates.
const tektonPipelineLabel = "tekton.dev/pipeline"

// StatusConditionReadyReason verifies that the Ready condition's reason is returned, or "" when absent.
var _ = Describe("StatusConditionReadyReason", func() {
	DescribeTable("returns the reason of the Ready condition",
		func(r maykonfluxcidevv1alpha1.Runner, expected string) {
			Expect(StatusConditionReadyReason(r)).Should(Equal(expected))
		},
		Entry("Ready is true with reason Ready",
			runnerWithReady(metav1.ConditionTrue, ConditionReasonReady), ConditionReasonReady),
		Entry("Ready is false with reason Cleaning",
			runnerWithReady(metav1.ConditionFalse, ConditionReasonCleaning), ConditionReasonCleaning),
		Entry("Ready is unknown with reason Initializing",
			runnerWithReady(metav1.ConditionUnknown, ConditionReasonInitializing), ConditionReasonInitializing),
		Entry("Ready condition is absent", runnerWithConditions(), ""),
		Entry("Ready condition has an empty reason",
			runnerWithReady(metav1.ConditionFalse, ""), ""),
	)
})

// IsReadyConditionSet verifies that the presence of the Ready condition is detected regardless of status.
var _ = Describe("IsReadyConditionSet", func() {
	DescribeTable("reports whether the Ready condition is present",
		func(r maykonfluxcidevv1alpha1.Runner, expected bool) {
			Expect(IsReadyConditionSet(r)).Should(Equal(expected))
		},
		Entry("Ready condition is true",
			runnerWithReady(metav1.ConditionTrue, ConditionReasonReady), true),
		Entry("Ready condition is false",
			runnerWithReady(metav1.ConditionFalse, ConditionReasonCleaning), true),
		Entry("Ready condition is unknown",
			runnerWithReady(metav1.ConditionUnknown, ConditionReasonInitializing), true),
		Entry("no conditions are present", runnerWithConditions(), false),
		Entry("only an unrelated condition type is present",
			runnerWithConditions(metav1.Condition{Type: "Other", Status: metav1.ConditionTrue, Reason: "Ok"}), false),
	)
})

// IsReady verifies that only a Ready condition with status True is reported as ready.
var _ = Describe("IsReady", func() {
	DescribeTable("reports whether the Ready condition is true",
		func(r maykonfluxcidevv1alpha1.Runner, expected bool) {
			Expect(IsReady(r)).Should(Equal(expected))
		},
		Entry("Ready condition is true",
			runnerWithReady(metav1.ConditionTrue, ConditionReasonReady), true),
		Entry("Ready condition is false",
			runnerWithReady(metav1.ConditionFalse, ConditionReasonCleaning), false),
		Entry("Ready condition is unknown",
			runnerWithReady(metav1.ConditionUnknown, ConditionReasonInitializing), false),
		Entry("Ready condition is absent", runnerWithConditions(), false),
	)
})

// IsNotReadyWithReason verifies that a false Ready condition matches only the requested reason.
var _ = Describe("IsNotReadyWithReason", func() {
	DescribeTable("reports whether the Ready condition is false with the given reason",
		func(r maykonfluxcidevv1alpha1.Runner, reason string, expected bool) {
			Expect(IsNotReadyWithReason(r, reason)).Should(Equal(expected))
		},
		Entry("false with the requested reason",
			runnerWithReady(metav1.ConditionFalse, ConditionReasonCleaning), ConditionReasonCleaning, true),
		Entry("false with a different reason",
			runnerWithReady(metav1.ConditionFalse, ConditionReasonInitializing), ConditionReasonCleaning, false),
		Entry("false with a case-different reason",
			runnerWithReady(metav1.ConditionFalse, ConditionReasonCleaning), "cleaning", false),
		Entry("true with the requested reason",
			runnerWithReady(metav1.ConditionTrue, ConditionReasonCleaning), ConditionReasonCleaning, false),
		Entry("unknown with the requested reason",
			runnerWithReady(metav1.ConditionUnknown, ConditionReasonCleaning), ConditionReasonCleaning, false),
		Entry("condition absent", runnerWithConditions(), ConditionReasonCleaning, false),
	)
})

// Reason predicates verify that each wrapper delegates to IsNotReadyWithReason with its own reason.
// Entries are batched per wrapper; the function name prefixes the entry text so a failure names its subject.
var _ = Describe("Reason predicates", func() {
	DescribeTable("reports whether the Runner is not ready with the wrapper's reason",
		func(check func(maykonfluxcidevv1alpha1.Runner) bool, r maykonfluxcidevv1alpha1.Runner, expected bool) {
			Expect(check(r)).Should(Equal(expected))
		},
		// IsCleaning
		Entry("IsCleaning: false with Cleaning",
			IsCleaning, runnerWithReady(metav1.ConditionFalse, ConditionReasonCleaning), true),
		Entry("IsCleaning: false with another reason",
			IsCleaning, runnerWithReady(metav1.ConditionFalse, ConditionReasonInitializing), false),
		Entry("IsCleaning: true with Cleaning",
			IsCleaning, runnerWithReady(metav1.ConditionTrue, ConditionReasonCleaning), false),
		Entry("IsCleaning: condition absent",
			IsCleaning, runnerWithConditions(), false),

		// IsInitializing
		Entry("IsInitializing: false with Initializing",
			IsInitializing, runnerWithReady(metav1.ConditionFalse, ConditionReasonInitializing), true),
		Entry("IsInitializing: false with another reason",
			IsInitializing, runnerWithReady(metav1.ConditionFalse, ConditionReasonCleaning), false),
		Entry("IsInitializing: true with Initializing",
			IsInitializing, runnerWithReady(metav1.ConditionTrue, ConditionReasonInitializing), false),
		Entry("IsInitializing: condition absent",
			IsInitializing, runnerWithConditions(), false),

		// IsInitializationFailed
		Entry("IsInitializationFailed: false with InitializationFailed",
			IsInitializationFailed, runnerWithReady(metav1.ConditionFalse, ConditionReasonInitializationFailed), true),
		Entry("IsInitializationFailed: false with another reason",
			IsInitializationFailed, runnerWithReady(metav1.ConditionFalse, ConditionReasonCleaning), false),
		Entry("IsInitializationFailed: true with InitializationFailed",
			IsInitializationFailed, runnerWithReady(metav1.ConditionTrue, ConditionReasonInitializationFailed), false),
		Entry("IsInitializationFailed: condition absent",
			IsInitializationFailed, runnerWithConditions(), false),
	)
})

// Fixed-message condition setters verify add, transition, and idempotent behavior for SetReady,
// SetNotReadyCleaning, and SetNotReadyInitializing. Entries are batched per setter.
var _ = Describe("Fixed-message condition setters", func() {
	DescribeTable("updates the Ready condition and reports whether it changed",
		func(
			setter func(*maykonfluxcidevv1alpha1.Runner) bool,
			initial maykonfluxcidevv1alpha1.Runner,
			expectedChanged bool,
			expectedStatus metav1.ConditionStatus,
			expectedReason string,
			expectedMessage string,
		) {
			Expect(setter(&initial)).Should(Equal(expectedChanged))
			expectSingleReadyCondition(initial, expectedStatus, expectedReason, expectedMessage)
		},
		// SetReady
		Entry("SetReady: adds Ready condition when absent",
			SetReady, runnerWithConditions(),
			true, metav1.ConditionTrue, ConditionReasonReady, "Ready"),
		Entry("SetReady: replaces Cleaning condition",
			SetReady, runnerWithReady(metav1.ConditionFalse, ConditionReasonCleaning),
			true, metav1.ConditionTrue, ConditionReasonReady, "Ready"),
		Entry("SetReady: reports no change when already Ready",
			SetReady, runnerReady("Ready"),
			false, metav1.ConditionTrue, ConditionReasonReady, "Ready"),

		// SetNotReadyCleaning
		Entry("SetNotReadyCleaning: adds Cleaning condition when absent",
			SetNotReadyCleaning, runnerWithConditions(),
			true, metav1.ConditionFalse, ConditionReasonCleaning, "Cleaning"),
		Entry("SetNotReadyCleaning: replaces Ready condition",
			SetNotReadyCleaning, runnerWithReady(metav1.ConditionTrue, ConditionReasonReady),
			true, metav1.ConditionFalse, ConditionReasonCleaning, "Cleaning"),
		Entry("SetNotReadyCleaning: reports no change when already Cleaning",
			SetNotReadyCleaning, runnerNotReady(ConditionReasonCleaning, "Cleaning"),
			false, metav1.ConditionFalse, ConditionReasonCleaning, "Cleaning"),

		// SetNotReadyInitializing
		Entry("SetNotReadyInitializing: adds Initializing condition when absent",
			SetNotReadyInitializing, runnerWithConditions(),
			true, metav1.ConditionFalse, ConditionReasonInitializing, "Initializing"),
		Entry("SetNotReadyInitializing: replaces Ready condition",
			SetNotReadyInitializing, runnerWithReady(metav1.ConditionTrue, ConditionReasonReady),
			true, metav1.ConditionFalse, ConditionReasonInitializing, "Initializing"),
		Entry("SetNotReadyInitializing: reports no change when already Initializing",
			SetNotReadyInitializing, runnerNotReady(ConditionReasonInitializing, "Initializing"),
			false, metav1.ConditionFalse, ConditionReasonInitializing, "Initializing"),
	)
})

// Custom-message condition setters verify add, transition, and idempotent behavior for
// SetNotReadyInitializationFailed and SetNotReadyCleaningFailed. Entries are batched per setter.
var _ = Describe("Custom-message condition setters", func() {
	DescribeTable("updates the Ready condition with the supplied message and reports whether it changed",
		func(
			setter func(*maykonfluxcidevv1alpha1.Runner, string) bool,
			initial maykonfluxcidevv1alpha1.Runner,
			message string,
			expectedChanged bool,
			expectedReason string,
		) {
			Expect(setter(&initial, message)).Should(Equal(expectedChanged))
			expectSingleReadyCondition(initial, metav1.ConditionFalse, expectedReason, message)
		},
		// SetNotReadyInitializationFailed
		Entry("SetNotReadyInitializationFailed: adds condition when absent",
			SetNotReadyInitializationFailed, runnerWithConditions(), "hook failed",
			true, ConditionReasonInitializationFailed),
		Entry("SetNotReadyInitializationFailed: replaces Ready condition",
			SetNotReadyInitializationFailed, runnerWithReady(metav1.ConditionTrue, ConditionReasonReady), "hook failed",
			true, ConditionReasonInitializationFailed),
		Entry("SetNotReadyInitializationFailed: reports no change when identical",
			SetNotReadyInitializationFailed, runnerNotReady(ConditionReasonInitializationFailed, "hook failed"),
			"hook failed", false, ConditionReasonInitializationFailed),

		// SetNotReadyCleaningFailed
		Entry("SetNotReadyCleaningFailed: adds condition when absent",
			SetNotReadyCleaningFailed, runnerWithConditions(), "cleanup error",
			true, ConditionReasonCleaningFailed),
		Entry("SetNotReadyCleaningFailed: replaces Ready condition",
			SetNotReadyCleaningFailed, runnerWithReady(metav1.ConditionTrue, ConditionReasonReady), "cleanup error",
			true, ConditionReasonCleaningFailed),
		Entry("SetNotReadyCleaningFailed: reports no change when identical",
			SetNotReadyCleaningFailed, runnerNotReady(ConditionReasonCleaningFailed, "cleanup error"),
			"cleanup error", false, ConditionReasonCleaningFailed),
	)
})

// SetReady verifies that setting Ready does not disturb unrelated conditions.
var _ = Describe("SetReady", func() {
	When("the Runner already carries an unrelated condition", func() {
		It("should leave the unrelated condition untouched", func() {
			other := metav1.Condition{
				Type:    "CustomCondition",
				Status:  metav1.ConditionTrue,
				Reason:  "Healthy",
				Message: "all good",
			}
			r := runnerWithConditions(other)

			Expect(SetReady(&r)).Should(BeTrue())
			Expect(r.Status.Conditions).Should(HaveLen(2))
			Expect(r.Status.Conditions).Should(ContainElement(other))
			ready := apimeta.FindStatusCondition(r.Status.Conditions, ConditionTypeReady)
			Expect(ready).ShouldNot(BeNil(), "Ready condition should exist")
			typeOf := func(c *metav1.Condition) string { return c.Type }
			statusOf := func(c *metav1.Condition) metav1.ConditionStatus { return c.Status }
			reasonOf := func(c *metav1.Condition) string { return c.Reason }
			messageOf := func(c *metav1.Condition) string { return c.Message }
			Expect(ready).Should(WithTransform(typeOf, Equal(ConditionTypeReady)), "Ready condition type")
			Expect(ready).Should(WithTransform(statusOf, Equal(metav1.ConditionTrue)), "Ready condition status is True")
			Expect(ready).Should(WithTransform(reasonOf, Equal(ConditionReasonReady)), "Ready condition reason")
			Expect(ready).Should(WithTransform(messageOf, Equal("Ready")), "Ready condition message")
		})
	})
})

// SetNotReady verifies that the Ready condition transitions to false with the given reason and message.
var _ = Describe("SetNotReady", func() {
	When("the Runner has no Ready condition", func() {
		It("should add a false condition with the given reason and message", func() {
			r := runnerWithConditions()

			Expect(SetNotReady(&r, ConditionReasonInitializing, "instance initializing")).Should(BeTrue())
			expectSingleReadyCondition(r, metav1.ConditionFalse, ConditionReasonInitializing, "instance initializing")
		})
	})

	When("transitioning from an existing Ready condition", func() {
		It("should replace a true Ready condition", func() {
			r := runnerWithReady(metav1.ConditionTrue, ConditionReasonReady)

			Expect(SetNotReady(&r, ConditionReasonCleaning, "instance cleaning")).Should(BeTrue())
			expectSingleReadyCondition(r, metav1.ConditionFalse, ConditionReasonCleaning, "instance cleaning")
		})

		It("should report a change and update the message when only the message differs", func() {
			r := runnerNotReady(ConditionReasonCleaning, "old message")

			Expect(SetNotReady(&r, ConditionReasonCleaning, "new message")).Should(BeTrue())
			expectSingleReadyCondition(r, metav1.ConditionFalse, ConditionReasonCleaning, "new message")
		})

		It("should report a change and update the reason when only the reason differs", func() {
			r := runnerNotReady(ConditionReasonInitializing, "instance busy")

			Expect(SetNotReady(&r, ConditionReasonCleaning, "instance busy")).Should(BeTrue())
			expectSingleReadyCondition(r, metav1.ConditionFalse, ConditionReasonCleaning, "instance busy")
		})
	})

	When("the Ready condition already matches", func() {
		It("should report no change and keep a single condition", func() {
			r := runnerNotReady(ConditionReasonInitializing, "instance initializing")

			Expect(SetNotReady(&r, ConditionReasonInitializing, "instance initializing")).Should(BeFalse())
			expectSingleReadyCondition(r, metav1.ConditionFalse, ConditionReasonInitializing, "instance initializing")
		})
	})
})

// IsReserved verifies that a Runner is reserved only when InUseBy has non-empty name and namespace.
var _ = Describe("IsReserved", func() {
	DescribeTable("reports whether the Runner is reserved",
		func(r maykonfluxcidevv1alpha1.Runner, expected bool) {
			Expect(IsReserved(r)).Should(Equal(expected))
		},
		Entry("non-empty name and namespace", runnerWithInUseBy(claimRef("claim-1", "ns-1")), true),
		Entry("nil InUseBy", runnerWithInUseBy(nil), false),
		Entry("empty name", runnerWithInUseBy(claimRef("", "ns-1")), false),
		Entry("empty namespace", runnerWithInUseBy(claimRef("claim-1", "")), false),
	)
})

// IsInUseBy verifies exact name and namespace matching against a Claim.
var _ = Describe("IsInUseBy", func() {
	DescribeTable("reports whether the Runner is in use by the given Claim",
		func(r maykonfluxcidevv1alpha1.Runner, c maykonfluxcidevv1alpha1.Claim, expected bool) {
			Expect(IsInUseBy(r, c)).Should(Equal(expected))
		},
		Entry("exact name and namespace match",
			runnerWithInUseBy(claimRef("claim-1", "ns-1")), claimWithMeta("claim-1", "ns-1", nil), true),
		Entry("different name",
			runnerWithInUseBy(claimRef("claim-1", "ns-1")), claimWithMeta("claim-2", "ns-1", nil), false),
		Entry("different namespace",
			runnerWithInUseBy(claimRef("claim-1", "ns-1")), claimWithMeta("claim-1", "ns-2", nil), false),
		Entry("nil InUseBy",
			runnerWithInUseBy(nil), claimWithMeta("claim-1", "ns-1", nil), false),
	)
})

// SetInUseBy verifies reservation stamping and that the Runner's pipeline label mirrors the Claim's.
var _ = Describe("SetInUseBy", func() {
	When("reserving an unreserved Runner", func() {
		It("should initialize nil Labels, copy the pipeline label, and set spec.inUseBy", func() {
			r := maykonfluxcidevv1alpha1.Runner{}
			c := claimWithMeta("claim-1", "tenant-ns", pipelineLabels("build-pipeline"))

			SetInUseBy(&r, c)

			Expect(r.Labels).Should(HaveKeyWithValue(tektonPipelineLabel, "build-pipeline"))
			Expect(r.Spec.InUseBy).Should(Equal(claimRef("claim-1", "tenant-ns")))
		})

		It("should preserve pre-existing unrelated labels", func() {
			r := runnerWithLabels(map[string]string{"app": "may"})
			c := claimWithMeta("claim-1", "tenant-ns", pipelineLabels("build-pipeline"))

			SetInUseBy(&r, c)

			Expect(r.Labels).Should(HaveKeyWithValue("app", "may"))
			Expect(r.Labels).Should(HaveKeyWithValue(tektonPipelineLabel, "build-pipeline"))
		})
	})

	When("the Runner already carries a pipeline label or reservation", func() {
		It("should overwrite the existing pipeline label with the Claim's", func() {
			r := runnerWithLabels(pipelineLabels("old-pipeline"))
			c := claimWithMeta("claim-1", "tenant-ns", pipelineLabels("new-pipeline"))

			SetInUseBy(&r, c)

			Expect(r.Labels).Should(HaveKeyWithValue(tektonPipelineLabel, "new-pipeline"))
		})

		It("should replace an existing reservation", func() {
			r := runnerWithInUseBy(claimRef("old-claim", "old-ns"))
			c := claimWithMeta("new-claim", "new-ns", nil)

			SetInUseBy(&r, c)

			Expect(r.Spec.InUseBy).Should(Equal(claimRef("new-claim", "new-ns")))
		})
	})

	When("the Claim has no pipeline label", func() {
		It("should not add a pipeline label", func() {
			r := maykonfluxcidevv1alpha1.Runner{}
			c := claimWithMeta("claim-1", "tenant-ns", nil)

			SetInUseBy(&r, c)

			Expect(r.Labels).ShouldNot(HaveKey(tektonPipelineLabel))
			Expect(r.Spec.InUseBy).Should(Equal(claimRef("claim-1", "tenant-ns")))
		})

		It("should drop a stale pipeline label and keep unrelated labels", func() {
			r := runnerWithLabels(map[string]string{"app": "may", tektonPipelineLabel: "old-pipeline"})
			c := claimWithMeta("claim-1", "tenant-ns", nil)

			SetInUseBy(&r, c)

			Expect(r.Labels).ShouldNot(HaveKey(tektonPipelineLabel))
			Expect(r.Labels).Should(HaveKeyWithValue("app", "may"))
		})
	})

	When("the Claim carries a pipeline label with an empty value", func() {
		It("should copy the empty value as the Claim states it", func() {
			r := runnerWithLabels(pipelineLabels("old-pipeline"))
			c := claimWithMeta("claim-1", "tenant-ns", pipelineLabels(""))

			SetInUseBy(&r, c)

			Expect(r.Labels).Should(HaveKeyWithValue(tektonPipelineLabel, ""))
		})
	})
})

// noHooks and noHook name the typed empty values the hook-status tables repeat.
var (
	noHooks = []maykonfluxcidevv1alpha1.RunnerHookStatus{}
	noHook  = (*maykonfluxcidevv1alpha1.RunnerHookStatus)(nil)
)

// IndexHookStatus verifies slice index lookup by hook name.
var _ = Describe("IndexHookStatus", func() {
	hooks := []maykonfluxcidevv1alpha1.RunnerHookStatus{
		{Hook: "first", Phase: corev1.PodSucceeded, Pod: "pod-1"},
		{Hook: "middle", Phase: corev1.PodRunning, Pod: "pod-2"},
		{Hook: "last", Phase: corev1.PodPending, Pod: "pod-3"},
	}
	dupHooks := []maykonfluxcidevv1alpha1.RunnerHookStatus{
		{Hook: "dup", Phase: corev1.PodSucceeded, Pod: "pod-a"},
		{Hook: "dup", Phase: corev1.PodFailed, Pod: "pod-b"},
	}

	DescribeTable("returns the index of the first matching hook status",
		func(slice []maykonfluxcidevv1alpha1.RunnerHookStatus, name string, expected int) {
			Expect(IndexHookStatus(slice, name)).Should(Equal(expected))
		},
		Entry("name at the first position", hooks, "first", 0),
		Entry("name at the middle position", hooks, "middle", 1),
		Entry("name at the last position", hooks, "last", 2),
		Entry("absent name", hooks, "missing", -1),
		Entry("empty slice", noHooks, "first", -1),
		Entry("duplicate names return the first index", dupHooks, "dup", 0),
	)
})

// FindHookStatus verifies pointer lookup by hook name and documents slice aliasing.
var _ = Describe("FindHookStatus", func() {
	hooks := []maykonfluxcidevv1alpha1.RunnerHookStatus{
		{Hook: "init", Phase: corev1.PodSucceeded, Pod: "pod-1"},
		{Hook: "cleanup", Phase: corev1.PodRunning, Pod: "pod-2"},
	}
	dupHooks := []maykonfluxcidevv1alpha1.RunnerHookStatus{
		{Hook: "dup", Phase: corev1.PodSucceeded, Pod: "pod-a"},
		{Hook: "dup", Phase: corev1.PodFailed, Pod: "pod-b"},
	}

	DescribeTable("returns a pointer to the matching hook status or nil",
		func(
			slice []maykonfluxcidevv1alpha1.RunnerHookStatus,
			name string,
			expected *maykonfluxcidevv1alpha1.RunnerHookStatus,
		) {
			Expect(FindHookStatus(slice, name)).Should(Equal(expected))
		},
		Entry("matching hook found", hooks, "cleanup", &maykonfluxcidevv1alpha1.RunnerHookStatus{
			Hook: "cleanup", Phase: corev1.PodRunning, Pod: "pod-2",
		}),
		Entry("absent name returns nil", hooks, "missing", noHook),
		Entry("empty slice returns nil", noHooks, "init", noHook),
		Entry("duplicate names return the first entry", dupHooks, "dup", &maykonfluxcidevv1alpha1.RunnerHookStatus{
			Hook: "dup", Phase: corev1.PodSucceeded, Pod: "pod-a",
		}),
	)

	When("mutating the returned pointer", func() {
		It("should mutate the underlying slice element", func() {
			localHooks := []maykonfluxcidevv1alpha1.RunnerHookStatus{
				{Hook: "init", Phase: corev1.PodPending, Pod: "pod-1"},
			}

			found := FindHookStatus(localHooks, "init")
			Expect(found).ShouldNot(BeNil())
			found.Phase = corev1.PodSucceeded

			Expect(localHooks[0].Phase).Should(Equal(corev1.PodSucceeded))
		})
	})
})

// readyCondition returns a Ready status condition with the given status and reason.
func readyCondition(status metav1.ConditionStatus, reason string) metav1.Condition {
	return metav1.Condition{
		Type:   ConditionTypeReady,
		Status: status,
		Reason: reason,
	}
}

// runnerWithConditions returns a Runner whose status carries the given conditions.
func runnerWithConditions(conditions ...metav1.Condition) maykonfluxcidevv1alpha1.Runner {
	return maykonfluxcidevv1alpha1.Runner{
		Status: maykonfluxcidevv1alpha1.RunnerStatus{
			Conditions: conditions,
		},
	}
}

// runnerWithReady returns a Runner with a single Ready condition.
func runnerWithReady(status metav1.ConditionStatus, reason string) maykonfluxcidevv1alpha1.Runner {
	return runnerWithConditions(readyCondition(status, reason))
}

// runnerReady returns a Runner whose Ready condition is true with the given message.
func runnerReady(message string) maykonfluxcidevv1alpha1.Runner {
	return runnerWithConditions(metav1.Condition{
		Type:    ConditionTypeReady,
		Status:  metav1.ConditionTrue,
		Reason:  ConditionReasonReady,
		Message: message,
	})
}

// runnerNotReady returns a Runner whose Ready condition is false with the given reason and message.
func runnerNotReady(reason, message string) maykonfluxcidevv1alpha1.Runner {
	return runnerWithConditions(metav1.Condition{
		Type:    ConditionTypeReady,
		Status:  metav1.ConditionFalse,
		Reason:  reason,
		Message: message,
	})
}

// runnerWithInUseBy returns a Runner whose Spec.InUseBy is set to ref.
func runnerWithInUseBy(ref *maykonfluxcidevv1alpha1.ClaimReference) maykonfluxcidevv1alpha1.Runner {
	return maykonfluxcidevv1alpha1.Runner{
		Spec: maykonfluxcidevv1alpha1.RunnerSpec{
			InUseBy: ref,
		},
	}
}

// runnerWithLabels returns a Runner carrying the given labels.
func runnerWithLabels(labels map[string]string) maykonfluxcidevv1alpha1.Runner {
	return maykonfluxcidevv1alpha1.Runner{
		ObjectMeta: metav1.ObjectMeta{
			Labels: labels,
		},
	}
}

// claimRef returns a ClaimReference with the given name and namespace.
func claimRef(name, namespace string) *maykonfluxcidevv1alpha1.ClaimReference {
	return &maykonfluxcidevv1alpha1.ClaimReference{
		Name:      name,
		Namespace: namespace,
	}
}

// claimWithMeta returns a Claim with the given name, namespace, and labels.
func claimWithMeta(name, namespace string, labels map[string]string) maykonfluxcidevv1alpha1.Claim {
	return maykonfluxcidevv1alpha1.Claim{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
			Labels:    labels,
		},
	}
}

// pipelineLabels returns a label set holding only the pipeline label with the given value.
func pipelineLabels(pipeline string) map[string]string {
	return map[string]string{tektonPipelineLabel: pipeline}
}

// expectSingleReadyCondition asserts that r has exactly one Ready condition with the given status, reason, and message.
func expectSingleReadyCondition(
	r maykonfluxcidevv1alpha1.Runner,
	status metav1.ConditionStatus,
	reason, message string,
) {
	GinkgoHelper()
	Expect(r.Status.Conditions).Should(HaveLen(1))
	Expect(r.Status.Conditions[0].Type).Should(Equal(ConditionTypeReady))
	Expect(r.Status.Conditions[0].Status).Should(Equal(status))
	Expect(r.Status.Conditions[0].Reason).Should(Equal(reason))
	Expect(r.Status.Conditions[0].Message).Should(Equal(message))
}
