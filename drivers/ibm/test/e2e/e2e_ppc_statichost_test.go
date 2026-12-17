//go:build e2e
// +build e2e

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
	"os/exec"

	"github.com/konflux-ci/may/drivers/ibm/test/utils"
	"github.com/konflux-ci/may/pkg/constants"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

const (
	ppcStaticHostTenantNamespace = "ppc-static-host"
)

func PPCStaticHostContexts() {
	Context("PPCStaticHostContexts", func() {
		BeforeAll(func() {
			By("creating tenant namespace")
			cmd := exec.Command("kubectl", "create", "namespace", ppcStaticHostTenantNamespace)
			_, err := utils.Run(cmd)
			Expect(err).NotTo(HaveOccurred())

			By("labeling the namespace as tenant (for Claimer to create Claims from Pods)")
			cmd = exec.Command("kubectl", "label", "--overwrite", "ns", ppcStaticHostTenantNamespace,
				constants.TenantNamespaceLabelKey+"="+constants.TenantNamespaceLabelValue)
			_, err = utils.Run(cmd)
			Expect(err).NotTo(HaveOccurred())
		})

		AfterAll(func() {
			By("deleting StaticHost and its Runners")
			cmd := exec.Command("kubectl", "delete", "statichost", "--all", "-n", ppcStaticHostTenantNamespace, "--ignore-not-found")
			_, _ = utils.Run(cmd)

			By("deleting StaticHost test namespace")
			cmd = exec.Command("kubectl", "delete", "namespace", ppcStaticHostTenantNamespace, "--ignore-not-found")
			_, _ = utils.Run(cmd)
		})

		It("creates a new PPC64 VM and moves it to healthy", func() {
			// TODO: will IBM be able to provision this VMs at all?
		})
	})
}
