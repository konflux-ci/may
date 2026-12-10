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
	"github.com/go-logr/logr"
	"k8s.io/apimachinery/pkg/labels"
	ctrl "sigs.k8s.io/controller-runtime"
)

var selector = labels.Set{
	"may.konflux-ci.dev/driver":            "ibm",
	"ibm.may.konflux-ci.dev/instance-type": "ppc",
}

func SetupWithManager(mgr ctrl.Manager, setupLog logr.Logger) error {
	// StaticHost
	if err := NewStaticHostReconciler(mgr.GetClient(), mgr.GetScheme()).
		SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "DynamicHostReconciler")
		return err
	}
	if err := NewStaticHostHealthcheckerReconciler(mgr.GetClient(), mgr.GetScheme()).
		SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "StaticHostPPCHealthcheckerReconciler")
		return err
	}

	// DynamicHost
	if err := NewDynamicHostReconciler(mgr.GetClient(), mgr.GetScheme()).
		SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "DynamicHostReconciler")
		return err
	}

	if err := NewDynamicHostHealthcheckerReconciler(mgr.GetClient(), mgr.GetScheme()).
		SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "DynamicHostPPCHealthcheckerReconciler")
		return err
	}
	return nil
}
