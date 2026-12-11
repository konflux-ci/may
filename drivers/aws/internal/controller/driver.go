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
	"net"
	"time"

	"github.com/go-logr/logr"
	maykonfluxcidevv1alpha1 "github.com/konflux-ci/may/api/v1alpha1"
	"github.com/konflux-ci/may/pkg/driver/conn"
	"k8s.io/apimachinery/pkg/labels"
	ctrl "sigs.k8s.io/controller-runtime"
)

const (
	// AWSDriverFinalizer is added to hosts managed by this driver.
	AWSDriverFinalizer = "drivers.may.konflux-ci.dev/aws"
	// DriverLabel selects hosts this driver should reconcile.
	DriverLabel = "may.konflux-ci.dev/driver"
	// DriverLabelValueAWS is the DriverLabel value for AWS-managed hosts.
	DriverLabelValueAWS = "aws"
)

var selector = labels.Set{
	DriverLabel: DriverLabelValueAWS,
}

func sshPingerBuilder(_ maykonfluxcidevv1alpha1.HostCoreSpec) conn.Pinger {
	return &conn.TCPPinger{Dialer: &net.Dialer{Timeout: 5 * time.Second}}
}

// SetupWithManager registers the AWS StaticHost and DynamicHost provisioners
// and healthcheckers.
func SetupWithManager(mgr ctrl.Manager, setupLog logr.Logger) error {
	if err := NewStaticHostReconciler(mgr.GetClient(), mgr.GetScheme()).
		SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "StaticHost")
		return err
	}
	if err := NewStaticHostHealthcheckerReconciler(mgr.GetClient(), mgr.GetScheme()).
		SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "StaticHostHealthchecker")
		return err
	}
	if err := NewDynamicHostReconciler(mgr.GetClient(), mgr.GetScheme()).
		SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "DynamicHost")
		return err
	}
	if err := NewDynamicHostHealthcheckerReconciler(mgr.GetClient(), mgr.GetScheme()).
		SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "DynamicHostHealthchecker")
		return err
	}
	return nil
}
