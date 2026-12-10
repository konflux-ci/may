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
	"strconv"
	"strings"

	"github.com/IBM-Cloud/power-go-client/power/models"
	maykonfluxcidevv1alpha1 "github.com/konflux-ci/may/api/v1alpha1"
)

func (c *ppcClient) CreateInstance(_ context.Context) error {
	m, err := ToPVMInstanceCreate(c.name, c.hostSpec)
	if err != nil {
		return err
	}

	_, err = c.piClient.Create(m)
	return err
}

func ToPVMInstanceCreate(name string, h maykonfluxcidevv1alpha1.HostCoreSpec) (*models.PVMInstanceCreate, error) {
	cores, err := strconv.ParseFloat(h.CloudProviderData[CloudProviderDataCores], 64)
	if err != nil {
		return nil, err
	}

	memory, err := strconv.ParseFloat(h.CloudProviderData[CloudProviderDataMemory], 64)
	if err != nil {
		return nil, err
	}

	netIds := strings.Split(h.CloudProviderData[CloudProviderDataNetworkIds], ",")
	tags := strings.Split(h.CloudProviderData[CloudProviderDataTags], ",")

	return &models.PVMInstanceCreate{
		ServerName:  &name,
		ImageID:     new(h.CloudProviderData[CloudProviderDataImageId]),
		Processors:  new(cores),
		ProcType:    new(h.CloudProviderData[CloudProviderDataProcType]),
		Memory:      new(memory),
		NetworkIDs:  netIds,
		KeyPairName: h.CloudProviderData[CloudProviderDataKeyPair],
		SysType:     h.CloudProviderData[CloudProviderDataSysType],
		UserData:    h.CloudProviderData[CloudProviderDataUserData],
		UserTags:    tags,
	}, nil
}
