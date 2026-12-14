package unitutils

import (
	"context"

	"github.com/onsi/ginkgo/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Registration is one recorded IndexField call.
type Registration struct {
	Object  client.Object
	Field   string
	Extract client.IndexerFunc
}

// RecordingFieldIndexer implements client.FieldIndexer and records each
// registration. FailAt is 1-based; when set, the call at that position returns
// Err. The zero value records successfully.
type RecordingFieldIndexer struct {
	Registrations []Registration
	FailAt        int
	Err           error
}

// IndexField records the registration and returns the configured error at FailAt.
func (f *RecordingFieldIndexer) IndexField(
	_ context.Context,
	object client.Object,
	field string,
	extract client.IndexerFunc,
) error {
	f.Registrations = append(f.Registrations, Registration{
		Object:  object,
		Field:   field,
		Extract: extract,
	})
	if f.FailAt == len(f.Registrations) {
		return f.Err
	}
	return nil
}

// Fields returns the registered field names in registration order.
func (f *RecordingFieldIndexer) Fields() []string {
	fields := make([]string, 0, len(f.Registrations))
	for _, registration := range f.Registrations {
		fields = append(fields, registration.Field)
	}
	return fields
}

// ObjectFor returns the object registered for field, failing the spec when absent.
func (f *RecordingFieldIndexer) ObjectFor(field string) client.Object {
	ginkgo.GinkgoHelper()
	for _, registration := range f.Registrations {
		if registration.Field == field {
			return registration.Object
		}
	}
	ginkgo.Fail("no field indexer registered for " + field)
	return nil
}

// Extractor returns the extractor registered for field, failing the spec when absent.
func (f *RecordingFieldIndexer) Extractor(field string) client.IndexerFunc {
	ginkgo.GinkgoHelper()
	for _, registration := range f.Registrations {
		if registration.Field == field {
			return registration.Extract
		}
	}
	ginkgo.Fail("no field indexer registered for " + field)
	return nil
}
