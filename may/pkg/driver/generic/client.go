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
	"context"

	maykonfluxcidevv1alpha1 "github.com/konflux-ci/may/api/v1alpha1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type ClientBuilder[T any] func(
	ctx context.Context,
	crClient client.Client,
	name, namespace string,
	hostSpec maykonfluxcidevv1alpha1.HostCoreSpec,
) (Client[T], error)

// Client is the cloud/provider API used by genericHostReconciler to manage a host instance.
//
// All methods must be idempotent. In particular, while GetExternalIPs returns found=false,
// the reconciler calls CreateInstance and requeues (every 10s); repeated CreateInstance
// calls are expected until the instance becomes visible to GetExternalIPs.
type Client[T any] interface {
	CreateInstance(ctx context.Context) error

	DeleteInstance(ctx context.Context) (T, bool, error)

	GetExternalIPs(ctx context.Context) ([]string, bool, error)
}
