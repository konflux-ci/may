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

package indexer

import (
	"context"

	"github.com/onsi/ginkgo/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// fieldIndexRegistration is one recorded IndexField call.
type fieldIndexRegistration struct {
	object  client.Object
	field   string
	extract client.IndexerFunc
}

// recordingFieldIndexer implements client.FieldIndexer and records each
// registration. failAt is 1-based; when set, the call at that position
// returns err. The zero value records successfully.
type recordingFieldIndexer struct {
	registrations []fieldIndexRegistration
	failAt        int
	err           error
}

// IndexField records the registration and returns the configured error at failAt.
func (f *recordingFieldIndexer) IndexField(
	_ context.Context,
	object client.Object,
	field string,
	extract client.IndexerFunc,
) error {
	f.registrations = append(f.registrations, fieldIndexRegistration{
		object:  object,
		field:   field,
		extract: extract,
	})
	if f.failAt == len(f.registrations) {
		return f.err
	}
	return nil
}

// Fields returns the registered field names in registration order.
func (f *recordingFieldIndexer) Fields() []string {
	fields := make([]string, 0, len(f.registrations))
	for _, registration := range f.registrations {
		fields = append(fields, registration.field)
	}
	return fields
}

// ObjectFor returns the object registered for field, failing the spec when absent.
func (f *recordingFieldIndexer) ObjectFor(field string) client.Object {
	ginkgo.GinkgoHelper()
	for _, registration := range f.registrations {
		if registration.field == field {
			return registration.object
		}
	}
	ginkgo.Fail("no field indexer registered for " + field)
	return nil
}

// Extractor returns the extractor registered for field, failing the spec when absent.
func (f *recordingFieldIndexer) Extractor(field string) client.IndexerFunc {
	ginkgo.GinkgoHelper()
	for _, registration := range f.registrations {
		if registration.field == field {
			return registration.extract
		}
	}
	ginkgo.Fail("no field indexer registered for " + field)
	return nil
}
