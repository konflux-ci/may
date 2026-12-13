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

package generic

import (
	maykonfluxcidevv1alpha1 "github.com/konflux-ci/may/api/v1alpha1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type GenericHost interface {
	client.Object

	GetHostCoreSpec() maykonfluxcidevv1alpha1.HostCoreSpec
	GetHostCommonStatus() maykonfluxcidevv1alpha1.HostCommonStatus
	SetHostCommonStatus(maykonfluxcidevv1alpha1.HostCommonStatus)

	*maykonfluxcidevv1alpha1.StaticHost | *maykonfluxcidevv1alpha1.DynamicHost
}

func newHost[T GenericHost]() T {
	var zero T
	switch any(zero).(type) {
	case *maykonfluxcidevv1alpha1.StaticHost:
		return any(&maykonfluxcidevv1alpha1.StaticHost{}).(T)
	case *maykonfluxcidevv1alpha1.DynamicHost:
		return any(&maykonfluxcidevv1alpha1.DynamicHost{}).(T)
	default:
		return zero
	}
}
