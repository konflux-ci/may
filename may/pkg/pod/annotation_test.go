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

package pod

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// HasFlavor verifies that a flavor annotation key is detected by prefix.
var _ = Describe("HasFlavor", func() {
	DescribeTable("reports whether any annotation key uses the flavor prefix",
		func(annotations map[string]string, expected bool) {
			Expect(HasFlavor(annotations)).Should(Equal(expected))
		},
		Entry("flavor annotation is present",
			map[string]string{KueueFlavorLabelPrefix + "linux-amd64": "true"}, true),
		Entry("annotation key is exactly the prefix",
			map[string]string{KueueFlavorLabelPrefix: "true"}, true),
		Entry("annotations are nil", nil, false),
		Entry("annotations are empty", map[string]string{}, false),
		Entry("annotations are unrelated",
			map[string]string{"example.com/key": "value"}, false),
		Entry("flavor prefix appears only in a value",
			map[string]string{"example.com/key": KueueFlavorLabelPrefix + "linux-amd64"}, false),
	)
})

// ExtractFlavor verifies that the flavor suffix and found flag are extracted from the key.
var _ = Describe("ExtractFlavor", func() {
	DescribeTable("extracts the flavor suffix from the annotation key",
		func(annotations map[string]string, expectedFlavor string, expectedFound bool) {
			flavor, found := ExtractFlavor(annotations)
			Expect(flavor).Should(Equal(expectedFlavor))
			Expect(found).Should(Equal(expectedFound))
		},
		Entry("flavor annotation is present",
			map[string]string{KueueFlavorLabelPrefix + "linux-amd64": "true"}, "linux-amd64", true),
		Entry("flavor contains dots",
			map[string]string{KueueFlavorLabelPrefix + "aws.linux.arm64": "true"}, "aws.linux.arm64", true),
		Entry("flavor suffix is empty",
			map[string]string{KueueFlavorLabelPrefix: "true"}, "", true),
		Entry("annotations are nil", nil, "", false),
		Entry("annotations are empty", map[string]string{}, "", false),
		Entry("annotations are unrelated",
			map[string]string{"example.com/key": "value"}, "", false),
	)
})
