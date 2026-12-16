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

package ec2

import (
	"errors"
	"fmt"

	"github.com/aws/smithy-go"
)

// InstanceNotFoundError is returned when an instance is missing, including after
// AWS has purged a terminated record (InvalidInstanceID.NotFound).
type InstanceNotFoundError struct {
	InstanceID string
	Err        error
}

func (e *InstanceNotFoundError) Error() string {
	if e == nil {
		return "EC2 instance not found"
	}
	if e.Err != nil {
		return fmt.Sprintf("EC2 instance %q not found: %s", e.InstanceID, e.Err.Error())
	}
	return fmt.Sprintf("EC2 instance %q not found", e.InstanceID)
}

func (e *InstanceNotFoundError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// IsInstanceNotFoundError reports whether err is or wraps an InstanceNotFoundError.
func IsInstanceNotFoundError(err error) bool {
	_, ok := errors.AsType[*InstanceNotFoundError](err)
	return ok
}

const invalidInstanceIDNotFound = "InvalidInstanceID.NotFound"

func isInvalidInstanceIDNotFound(err error) bool {
	apiErr, ok := errors.AsType[smithy.APIError](err)
	return ok && apiErr.ErrorCode() == invalidInstanceIDNotFound
}
