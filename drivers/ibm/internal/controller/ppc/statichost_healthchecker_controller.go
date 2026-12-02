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

	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	maykonfluxcidevv1alpha1 "github.com/konflux-ci/may/api/v1alpha1"
	"github.com/konflux-ci/may/pkg/driver/conn"
	"github.com/konflux-ci/may/pkg/driver/generic"
)

// StaticHostHealthcheckerReconciler reconciles a StaticHostHealthchecker object
type StaticHostHealthcheckerReconciler struct {
	generic.HealthcheckerReconciler
}

// +kubebuilder:rbac:groups=may.konflux-ci.dev,resources=statichosts,verbs=get;list;watch;update;patch
// +kubebuilder:rbac:groups=may.konflux-ci.dev,resources=statichosts/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=may.konflux-ci.dev,resources=statichosts/finalizers,verbs=update

func NewStaticHostHealthcheckerReconciler(cli client.Client, scheme *runtime.Scheme) StaticHostHealthcheckerReconciler {
	tcpPingerBuilder := func(h maykonfluxcidevv1alpha1.HostCoreSpec) conn.Pinger {
		return &conn.TCPPinger{Dialer: &net.Dialer{Timeout: 1 * time.Minute}}
	}

	return StaticHostHealthcheckerReconciler{
		HealthcheckerReconciler: generic.NewGenericHostHealthcheckerReconciler[*maykonfluxcidevv1alpha1.StaticHost](
			cli, scheme, "statichost-healthchecker-ibm-ppc", selector, tcpPingerBuilder,
		),
	}
}
