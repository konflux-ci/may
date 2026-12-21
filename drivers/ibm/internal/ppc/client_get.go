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
	"maps"
	"slices"

	"github.com/IBM-Cloud/power-go-client/power/models"
)

func (c *ppcClient) GetExternalIPs(_ context.Context) ([]string, bool, error) {
	i, err := c.getInstance()
	switch {
	case err != nil:
		return nil, true, err

	case i == nil:
		return nil, false, nil

	default:
		addrs := make(map[string]struct{}, len(i.Networks))
		for _, n := range i.Networks {
			if n != nil && n.ExternalIP != "" {
				addrs[n.ExternalIP] = struct{}{}
			}
		}
		uniqueAddrs := slices.Collect(maps.Keys(addrs))
		return uniqueAddrs, true, nil
	}
}

func (c *ppcClient) getInstance() (*models.PVMInstanceReference, error) {
	ii, err := c.piClient.GetAll()
	if err != nil {
		return nil, err
	}

	for _, i := range ii.PvmInstances {
		if i != nil && i.ServerName != nil && *i.ServerName == c.name {
			return i, nil
		}
	}
	return nil, nil
}
