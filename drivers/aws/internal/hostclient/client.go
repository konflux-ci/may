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

package hostclient

import (
	"context"

	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	maykonfluxcidevv1alpha1 "github.com/konflux-ci/may/api/v1alpha1"
	internalclient "github.com/konflux-ci/may/drivers/aws/internal/client"
	internalconfig "github.com/konflux-ci/may/drivers/aws/internal/config"
	internalec2 "github.com/konflux-ci/may/drivers/aws/internal/ec2"
	"github.com/konflux-ci/may/pkg/driver/generic"
	k8stypes "k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

var _ generic.ClientBuilder[*ec2types.Instance] = NewStatic
var _ generic.ClientBuilder[*ec2types.Instance] = NewDynamic

type instanceAPI interface {
	LaunchInstance(ctx context.Context, cfg internalconfig.AWSConfiguration, clientToken string) (string, error)
	DescribeInstanceByClientToken(ctx context.Context, clientToken string, strictPublicAddress bool) (internalec2.InstanceDetails, bool, error)
	TerminateInstance(ctx context.Context, instanceID string) error
}

// hostClient implements generic.Client by launching with ClientToken = host UID
// and looking the instance up by that token. The generic reconciler does not
// persist an instance ID; this is the AWS-safe substitute until Create returns
// an ID the Host can store.
type hostClient struct {
	ec2          instanceAPI
	cfg          internalconfig.AWSConfiguration
	clientToken  string
	strictPublic bool
}

// NewStatic builds a generic EC2 client for a StaticHost.
func NewStatic(
	ctx context.Context,
	crClient client.Client,
	name, namespace string,
	_ maykonfluxcidevv1alpha1.HostCoreSpec,
) (generic.Client[*ec2types.Instance], error) {
	host := &maykonfluxcidevv1alpha1.StaticHost{}
	if err := crClient.Get(ctx, k8stypes.NamespacedName{Name: name, Namespace: namespace}, host); err != nil {
		return nil, err
	}
	cfg, err := internalconfig.GetStaticAWSConfiguration(ctx, host)
	if err != nil {
		return nil, err
	}
	sdk, err := internalclient.NewStaticEC2Client(ctx, host)
	if err != nil {
		return nil, err
	}
	return newHostClient(internalec2.NewClient(sdk), cfg, string(host.UID)), nil
}

// NewDynamic builds a generic EC2 client for a DynamicHost.
func NewDynamic(
	ctx context.Context,
	crClient client.Client,
	name, namespace string,
	_ maykonfluxcidevv1alpha1.HostCoreSpec,
) (generic.Client[*ec2types.Instance], error) {
	host := &maykonfluxcidevv1alpha1.DynamicHost{}
	if err := crClient.Get(ctx, k8stypes.NamespacedName{Name: name, Namespace: namespace}, host); err != nil {
		return nil, err
	}
	cfg, err := internalconfig.GetDynamicAWSConfiguration(ctx, host)
	if err != nil {
		return nil, err
	}
	sdk, err := internalclient.NewDynamicEC2Client(ctx, host)
	if err != nil {
		return nil, err
	}
	return newHostClient(internalec2.NewClient(sdk), cfg, string(host.UID)), nil
}

func newHostClient(ec2 instanceAPI, cfg internalconfig.AWSConfiguration, clientToken string) *hostClient {
	return &hostClient{
		ec2:          ec2,
		cfg:          cfg,
		clientToken:  clientToken,
		strictPublic: cfg.StrictPublicAddress,
	}
}

func (c *hostClient) CreateInstance(ctx context.Context) error {
	_, err := c.ec2.LaunchInstance(ctx, c.cfg, c.clientToken)
	return err
}

func (c *hostClient) GetExternalIPs(ctx context.Context) ([]string, bool, error) {
	details, found, err := c.ec2.DescribeInstanceByClientToken(ctx, c.clientToken, c.strictPublic)
	if err != nil {
		return nil, false, err
	}
	if !found {
		return nil, false, nil
	}
	if details.State == ec2types.InstanceStateNameTerminated {
		return nil, true, &internalec2.InstanceNotRunningError{
			InstanceID: details.InstanceID,
			State:      details.State,
		}
	}
	if details.Address == "" {
		return nil, true, nil
	}
	return []string{details.Address}, true, nil
}

func (c *hostClient) DeleteInstance(ctx context.Context) (*ec2types.Instance, bool, error) {
	details, found, err := c.ec2.DescribeInstanceByClientToken(ctx, c.clientToken, c.strictPublic)
	if err != nil {
		return nil, false, err
	}
	if !found || details.State == ec2types.InstanceStateNameTerminated {
		return nil, true, nil
	}
	if details.State == ec2types.InstanceStateNameShuttingDown {
		return nil, false, nil
	}
	if err := c.ec2.TerminateInstance(ctx, details.InstanceID); err != nil {
		if internalec2.IsInstanceNotFoundError(err) {
			return nil, true, nil
		}
		return nil, false, err
	}
	return nil, false, nil
}
