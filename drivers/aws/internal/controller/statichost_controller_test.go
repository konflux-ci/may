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

package controller

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/client-go/kubernetes/scheme"
)

var _ = Describe("StaticHost Controller", func() {
	It("constructs a generic StaticHost reconciler", func() {
		r := NewStaticHostReconciler(k8sClient, scheme.Scheme)
		Expect(r.Reconciler).NotTo(BeNil())
	})

	It("constructs a StaticHost healthchecker", func() {
		r := NewStaticHostHealthcheckerReconciler(k8sClient, scheme.Scheme)
		Expect(r.Reconciler).NotTo(BeNil())
	})
})
