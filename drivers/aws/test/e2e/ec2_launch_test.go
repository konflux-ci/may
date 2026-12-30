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

import "testing"

func TestEC2LaunchSkipReason(t *testing.T) {
	keys := []string{
		envEC2Launch,
		envEC2Region,
		envEC2SubnetID,
		envEC2SecurityGroup,
		envEC2AMI,
		envEC2InstanceType,
	}
	for _, key := range keys {
		t.Setenv(key, "")
	}

	if got := ec2LaunchSkipReason(); got == "" {
		t.Fatal("expected a skip reason when launch settings are empty")
	}

	t.Setenv(envEC2Launch, "true")
	for _, key := range []string{envEC2Region, envEC2SubnetID, envEC2SecurityGroup, envEC2AMI, envEC2InstanceType} {
		if got := ec2LaunchSkipReason(); got == "" {
			t.Fatalf("expected a skip reason before %s was set", key)
		}
		t.Setenv(key, "set")
	}

	if got := ec2LaunchSkipReason(); got != "" {
		t.Fatalf("expected launch to be enabled, got %q", got)
	}
}

func TestEC2RunID(t *testing.T) {
	t.Setenv(envEC2RunID, "")
	if got := ec2RunID(); got != "local" {
		t.Fatalf("expected local run id, got %q", got)
	}

	t.Setenv(envEC2RunID, "123")
	if got := ec2RunID(); got != "123" {
		t.Fatalf("expected run id 123, got %q", got)
	}
}

func TestEC2InstanceName(t *testing.T) {
	t.Setenv(envEC2RunID, "")
	if got := ec2InstanceName(); got != "may-e2e-test-local" {
		t.Fatalf("expected local instance name, got %q", got)
	}

	t.Setenv(envEC2RunID, "123")
	if got := ec2InstanceName(); got != "may-e2e-test-123" {
		t.Fatalf("expected CI instance name, got %q", got)
	}
}
