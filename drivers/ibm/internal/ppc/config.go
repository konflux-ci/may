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

package ppc

import (
	"context"

	"github.com/IBM-Cloud/power-go-client/ibmpisession"
	"github.com/IBM/go-sdk-core/v5/core"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	maykonfluxcidevv1alpha1 "github.com/konflux-ci/may/api/v1alpha1"
)

const (
	CloudProviderDataZone         string = "Zone"
	CloudProviderDataAccountId    string = "AccountId"
	CloudProviderDataApiKeySecret string = "ApiKeySecret"
	ApiKeySecretKey               string = "api-key"
)

// +kubebuilder:rbac:groups="",resources=secrets,namespace=system,verbs=get;list;watch

func readIBMPIOptions(ctx context.Context, c client.Client, h maykonfluxcidevv1alpha1.HostCoreSpec, namespace string) (*ibmpisession.IBMPIOptions, error) {
	apiKey, err := getAPIKeyFromSecret(ctx, c, h, namespace)
	if err != nil {
		return nil, err
	}

	return &ibmpisession.IBMPIOptions{
		Authenticator: &core.IamAuthenticator{
			ApiKey: apiKey,
		},
		UserAccount: h.CloudProviderData[CloudProviderDataAccountId],
		Zone:        h.CloudProviderData[CloudProviderDataZone],
	}, nil
}

func getAPIKeyFromSecret(ctx context.Context, c client.Client, h maykonfluxcidevv1alpha1.HostCoreSpec, namespace string) (string, error) {
	as, ok := h.CloudProviderData[CloudProviderDataApiKeySecret]
	if !ok {
		return "", nil
	}

	key := types.NamespacedName{Namespace: namespace, Name: as}
	s := corev1.Secret{}
	if err := c.Get(ctx, key, &s); err != nil {
		return "", err
	}

	return string(s.Data[ApiKeySecretKey]), nil
}
