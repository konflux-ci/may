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
	"net"
	"time"

	"github.com/konflux-ci/may/pkg/driver/conn"
	"github.com/konflux-ci/may/pkg/driver/generic"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	maykonfluxcidevv1alpha1 "github.com/konflux-ci/may/api/v1alpha1"
)

// DynamicHostHealthcheckerReconciler reconciles a DynamicHostHealthchecker object
type DynamicHostHealthcheckerReconciler struct {
	generic.HealthcheckerReconciler
}

// +kubebuilder:rbac:groups=may.konflux-ci.dev,resources=dynamichosts,verbs=get;list;watch;update;patch
// +kubebuilder:rbac:groups=may.konflux-ci.dev,resources=dynamichosts/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=may.konflux-ci.dev,resources=dynamichosts/finalizers,verbs=update

func NewDynamicHostHealthcheckerReconciler(cli client.Client, scheme *runtime.Scheme) DynamicHostHealthcheckerReconciler {
	tcpPingerBuilder := func(_ maykonfluxcidevv1alpha1.HostCoreSpec) conn.Pinger {
		return &conn.TCPPinger{Dialer: &net.Dialer{Timeout: 1 * time.Minute}}
	}

	return DynamicHostHealthcheckerReconciler{
		HealthcheckerReconciler: generic.NewGenericHostHealthcheckerReconciler[*maykonfluxcidevv1alpha1.DynamicHost](
			cli, scheme, "dynamichost-healthchecker-ibm-ppc", selector, tcpPingerBuilder,
		),
	}
}
