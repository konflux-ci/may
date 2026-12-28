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

package controller

import (
	maykonfluxcidevv1alpha1 "github.com/konflux-ci/may/api/v1alpha1"
	"github.com/konflux-ci/may/drivers/aws/internal/hostclient"
	"github.com/konflux-ci/may/pkg/driver/generic"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// DynamicHostReconciler reconciles AWS-labeled DynamicHost objects.
type DynamicHostReconciler struct {
	generic.Reconciler
}

// +kubebuilder:rbac:groups=may.konflux-ci.dev,resources=dynamichosts,verbs=get;list;watch;update;patch
// +kubebuilder:rbac:groups=may.konflux-ci.dev,resources=dynamichosts/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=may.konflux-ci.dev,resources=dynamichosts/finalizers,verbs=update

func NewDynamicHostReconciler(cli client.Client, scheme *runtime.Scheme) DynamicHostReconciler {
	return DynamicHostReconciler{
		Reconciler: generic.NewGenericHostReconciler[*maykonfluxcidevv1alpha1.DynamicHost](
			cli, scheme, "dynamichost-aws", selector, hostclient.NewDynamic, AWSDriverFinalizer,
		),
	}
}
