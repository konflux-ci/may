package unitutils_test

import (
	"context"
	"errors"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"sigs.k8s.io/controller-runtime/pkg/client"

	maykonfluxcidevv1alpha1 "github.com/konflux-ci/may/api/v1alpha1"
	unitutils "github.com/konflux-ci/may/test/unit-utils"
)

const readyField = "status.ready"

var _ = Describe("RecordingFieldIndexer", func() {
	extract := func(client.Object) []string { return []string{"value"} }
	ctx := context.Background()

	var indexer *unitutils.RecordingFieldIndexer

	BeforeEach(func() {
		indexer = &unitutils.RecordingFieldIndexer{}
	})

	It("records a registration and exposes it by field", func() {
		obj := &maykonfluxcidevv1alpha1.Runner{}
		Expect(indexer.IndexField(ctx, obj, readyField, extract)).Should(Succeed())

		Expect(indexer.Registrations).Should(HaveLen(1))
		Expect(indexer.Fields()).Should(ConsistOf(readyField))
		Expect(indexer.ObjectFor(readyField)).Should(BeIdenticalTo(obj))
		Expect(indexer.Extractor(readyField)(obj)).Should(Equal([]string{"value"}))
	})

	It("fails only at the configured registration", func() {
		sentinel := errors.New("registration failed")
		indexer.FailAt = 2
		indexer.Err = sentinel

		Expect(indexer.IndexField(ctx, &maykonfluxcidevv1alpha1.Runner{}, "first", extract)).
			Should(Succeed())
		Expect(indexer.IndexField(ctx, &maykonfluxcidevv1alpha1.Runner{}, "second", extract)).
			Should(MatchError(sentinel))
		Expect(indexer.IndexField(ctx, &maykonfluxcidevv1alpha1.Runner{}, "third", extract)).
			Should(Succeed())

		Expect(indexer.Fields()).Should(Equal([]string{"first", "second", "third"}))
	})
})
