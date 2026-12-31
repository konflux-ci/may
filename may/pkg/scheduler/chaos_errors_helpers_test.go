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

package scheduler

import (
	"errors"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation/field"
)

const chaosAPIGroup = "may.konflux-ci.dev"

func injectedErrorMessage(call chaosCall) string {
	target := call.Key.String()
	if call.Key.Name == "" {
		target = call.Kind
	}
	return fmt.Sprintf("chaos: injected %s failure #%d for %s", call.Op, call.N, target)
}

func chaosGroupResource(resource string) schema.GroupResource {
	return schema.GroupResource{Group: chaosAPIGroup, Resource: resource}
}

func chaosConflict(resource, name string) error {
	return apierrors.NewConflict(chaosGroupResource(resource), name,
		errors.New("the object has been modified; please apply your changes to the latest version and try again"))
}

func chaosTimeout(op chaosOp, name string) error {
	return apierrors.NewTimeoutError(fmt.Sprintf("chaos: %s of %s timed out", op, name), 1)
}

func chaosForbidden(resource, name string) error {
	return apierrors.NewForbidden(chaosGroupResource(resource), name, errors.New("chaos: injected denial"))
}

func chaosInvalid(kind, name, fieldPath, detail string) error {
	return apierrors.NewInvalid(schema.GroupKind{Group: chaosAPIGroup, Kind: kind}, name,
		field.ErrorList{field.Forbidden(field.NewPath(fieldPath), detail)})
}
