package generic

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	maykonfluxcidevv1alpha1 "github.com/konflux-ci/may/api/v1alpha1"
)

var _ = Describe("GenericHost", func() {

	Context("newHost", func() {
		It("returns a StaticHost", func() {
			a := newHost[*maykonfluxcidevv1alpha1.StaticHost]()
			Expect(a).To(BeAssignableToTypeOf(&maykonfluxcidevv1alpha1.StaticHost{}))
			Expect(a).NotTo(BeNil())
		})

		It("returns the DynamicHost's HostCommonStatus", func() {
			a := newHost[*maykonfluxcidevv1alpha1.DynamicHost]()
			Expect(a).To(BeAssignableToTypeOf(&maykonfluxcidevv1alpha1.DynamicHost{}))
			Expect(a).NotTo(BeNil())
		})
	})
})
