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
	"errors"

	"github.com/IBM-Cloud/power-go-client/power/models"
)

func (c *ppcClient) DeleteInstance(_ context.Context) (*models.PVMInstanceReference, bool, error) {
	m, err := c.getInstance()
	if err != nil {
		return nil, false, err
	}

	// delete the VM if it's not already deleted or deleting
	if m != nil {
		if m.Status != nil && *m.Status == "DELETING" {
			// wait some time before rechecking
			return m, false, nil
		}

		// IBM returned a reference with no usable ID; a retry will not help, but removing the finalizer would
		// orphan the VM.
		if *m.PvmInstanceID == "" {
			return m, false, errors.New("ppc instance reports an empty PvmInstanceID")
		}

		return m, false, c.piClient.Delete(*m.PvmInstanceID)
	}

	// gone
	return nil, true, nil
}
