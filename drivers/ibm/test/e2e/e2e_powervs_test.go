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
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/konflux-ci/may/drivers/ibm/test/utils"
)

const (
	powervsAPIKeySecretName = "ibm-powervs-api-key"
	powervsAPIKeySecretKey  = "api-key"
	powervsFlavor           = "ibm-powervs"

	envPowerVSWorkspaceID = "IBM_POWERVS_WORKSPACE_ID"
	envPowerVSRunID       = "IBM_POWERVS_RUN_ID"
)

// powervsStaticHostSpecs creates one PowerVS StaticHost when the CI settings
// are present. The driver reads cloudProviderData keys below and the API key
// from a Secret in the host namespace.
func powervsStaticHostSpecs() {
	When("a PowerVS workspace is configured", func() {
		It("should publish an external address for the StaticHost", func(ctx SpecContext) {
			if os.Getenv(envPowerVSWorkspaceID) == "" {
				Skip("IBM_POWERVS_WORKSPACE_ID is unset; skipping PowerVS StaticHost provisioning")
			}

			hostName := powervsHostName()
			secretPath := writeManifest(powervsAPIKeySecret())
			DeferCleanup(func() {
				Expect(os.Remove(secretPath)).Should(Succeed())
			})
			DeferCleanup(func(ctx SpecContext) {
				By("deleting the PowerVS API key Secret")
				cmd := exec.CommandContext(ctx, "kubectl", "delete", "secret", powervsAPIKeySecretName,
					"-n", namespace, "--ignore-not-found", "--wait=true", "--timeout=2m")
				_, err := utils.Run(cmd)
				Expect(err).ShouldNot(HaveOccurred())
			}, NodeTimeout(3*time.Minute))

			By("creating the PowerVS API key Secret")
			_, err := utils.Run(exec.CommandContext(ctx, "kubectl", "apply", "-f", secretPath))
			Expect(err).ShouldNot(HaveOccurred())

			hostPath := writeManifest(powervsStaticHost(hostName))
			DeferCleanup(func() {
				Expect(os.Remove(hostPath)).Should(Succeed())
			})
			DeferCleanup(func(ctx SpecContext) {
				By("deleting the PowerVS StaticHost")
				cmd := exec.CommandContext(ctx, "kubectl", "delete", "statichost", hostName,
					"-n", namespace, "--ignore-not-found", "--wait=true", "--timeout=12m")
				_, err := utils.Run(cmd)
				Expect(err).ShouldNot(HaveOccurred())
			}, NodeTimeout(13*time.Minute))

			By("creating the PowerVS StaticHost")
			_, err = utils.Run(exec.CommandContext(ctx, "kubectl", "apply", "-f", hostPath))
			Expect(err).ShouldNot(HaveOccurred())

			By("waiting for an external address")
			Eventually(func(g Gomega) {
				cmd := exec.CommandContext(ctx, "kubectl", "get", "statichost", hostName,
					"-n", namespace, "-o", "jsonpath={.status.externalAddresses[0]}")
				output, err := utils.Run(cmd)
				g.Expect(err).ShouldNot(HaveOccurred())
				g.Expect(output).ShouldNot(BeEmpty())
			}).WithContext(ctx).WithTimeout(20 * time.Minute).Should(Succeed())
		}, SpecTimeout(35*time.Minute))
	})
}

func powervsHostName() string {
	runID := os.Getenv(envPowerVSRunID)
	if runID == "" {
		runID = "local"
	}
	return fmt.Sprintf("powervs-%s", runID)
}

func powervsAPIKeySecret() map[string]any {
	return map[string]any{
		"apiVersion": "v1",
		"kind":       "Secret",
		"metadata": map[string]string{
			"name":      powervsAPIKeySecretName,
			"namespace": namespace,
		},
		"stringData": map[string]string{
			powervsAPIKeySecretKey: mustEnv("IBM_API_KEY"),
		},
	}
}

func powervsStaticHost(name string) map[string]any {
	return map[string]any{
		"apiVersion": "may.konflux-ci.dev/v1alpha1",
		"kind":       "StaticHost",
		"metadata": map[string]any{
			"name":      name,
			"namespace": namespace,
			"labels": map[string]string{
				"may.konflux-ci.dev/driver":            "ibm",
				"ibm.may.konflux-ci.dev/instance-type": "ppc",
			},
		},
		"spec": map[string]any{
			"flavor": powervsFlavor,
			"status": "Ready",
			"rootKey": map[string]string{
				"name": "ibm-powervs-root-key",
			},
			"cloudProviderData": map[string]string{
				"WorkspaceId":  mustEnv(envPowerVSWorkspaceID),
				"Zone":         mustEnv("IBM_POWERVS_ZONE"),
				"AccountId":    mustEnv("IBM_POWERVS_ACCOUNT_ID"),
				"ApiKeySecret": powervsAPIKeySecretName,
				"imageId":      mustEnv("IBM_POWERVS_IMAGE_ID"),
				"cores":        mustEnv("IBM_POWERVS_CORES"),
				"procType":     mustEnv("IBM_POWERVS_PROC_TYPE"),
				"memory":       mustEnv("IBM_POWERVS_MEMORY"),
				"networkIds":   mustEnv("IBM_POWERVS_NETWORK_IDS"),
				"keyPair":      mustEnv("IBM_POWERVS_KEY_PAIR"),
				"sysType":      mustEnv("IBM_POWERVS_SYS_TYPE"),
			},
			"runners": map[string]any{
				"instances": 0,
				"resources": map[string]string{
					powervsFlavor: "1",
				},
			},
		},
	}
}

func mustEnv(key string) string {
	value := os.Getenv(key)
	Expect(value).ShouldNot(BeEmpty(), "%s must be set when %s is set", key, envPowerVSWorkspaceID)
	return value
}

func writeManifest(obj map[string]any) string {
	body, err := json.MarshalIndent(obj, "", "  ")
	Expect(err).ShouldNot(HaveOccurred())

	file, err := os.CreateTemp("", "powervs-*.json")
	Expect(err).ShouldNot(HaveOccurred())
	Expect(os.Chmod(file.Name(), 0o600)).Should(Succeed())
	_, err = file.Write(body)
	Expect(err).ShouldNot(HaveOccurred())
	Expect(file.Close()).Should(Succeed())
	return file.Name()
}
