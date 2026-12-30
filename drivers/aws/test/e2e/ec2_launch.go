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

import "os"

const (
	envEC2Launch        = "AWS_E2E_LAUNCH"
	envEC2Region        = "AWS_REGION"
	envEC2SubnetID      = "AWS_SUBNET_ID"
	envEC2SecurityGroup = "AWS_SECURITY_GROUP_ID"
	envEC2AMI           = "AWS_AMI_ID"
	envEC2InstanceType  = "AWS_INSTANCE_TYPE"
	envEC2RunID         = "AWS_E2E_RUN_ID"
	ec2CIRunTagKey      = "may.konflux-ci.dev/ci-run"
	ec2NameTagKey       = "Name"
	ec2InstanceNameBase = "may-e2e-test"
)

// ec2LaunchSkipReason reports why the EC2 launch spec should skip.
// An empty string means the workflow asked for a launch and the placement
// settings are present. Credentials still come from the process environment.
func ec2LaunchSkipReason() string {
	if os.Getenv(envEC2Launch) != "true" {
		return envEC2Launch + " is not true; skipping EC2 launch"
	}
	for _, key := range []string{
		envEC2Region,
		envEC2SubnetID,
		envEC2SecurityGroup,
		envEC2AMI,
		envEC2InstanceType,
	} {
		if os.Getenv(key) == "" {
			return key + " is unset; skipping EC2 launch"
		}
	}
	return ""
}

func ec2RunID() string {
	if runID := os.Getenv(envEC2RunID); runID != "" {
		return runID
	}
	return "local"
}

// ec2InstanceName is the EC2 console Name tag for an instance this suite launches.
// The may-e2e-test prefix identifies the project; the run id distinguishes CI runs.
func ec2InstanceName() string {
	return ec2InstanceNameBase + "-" + ec2RunID()
}
