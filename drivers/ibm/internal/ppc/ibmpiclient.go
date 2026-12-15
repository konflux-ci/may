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

	"github.com/IBM-Cloud/power-go-client/clients/instance"
	"github.com/IBM-Cloud/power-go-client/ibmpisession"
	"github.com/IBM-Cloud/power-go-client/power/models"
	maykonfluxcidevv1alpha1 "github.com/konflux-ci/may/api/v1alpha1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	CloudProviderDataWorkspaceId string = "WorkspaceId"
)

type IBMPIInstanceClient interface {
	Create(body *models.PVMInstanceCreate) (*models.PVMInstanceList, error)
	Delete(id string) error
	GetAll() (*models.PVMInstances, error)
}

func NewIBMPIInstanceClient(
	ctx context.Context,
	c client.Client,
	namespace string,
	h maykonfluxcidevv1alpha1.HostCoreSpec,
) (IBMPIInstanceClient, error) {
	o, err := readIBMPIOptions(ctx, c, h, namespace)
	if err != nil {
		return nil, err
	}

	s, err := ibmpisession.NewIBMPISession(o)
	if err != nil {
		return nil, err
	}

	workspaceId := h.CloudProviderData[CloudProviderDataWorkspaceId]
	return instance.NewIBMPIInstanceClient(ctx, s, workspaceId), nil
}
