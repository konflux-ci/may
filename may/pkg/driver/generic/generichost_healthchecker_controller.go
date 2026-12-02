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

package generic

import (
	"context"
	"errors"
	"time"

	maykonfluxcidevv1alpha1 "github.com/konflux-ci/may/api/v1alpha1"
	"github.com/konflux-ci/may/pkg/driver/conn"
	kerrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
)

func NewGenericHostHealthcheckerReconciler[O GenericHost](
	cli client.Client,
	scheme *runtime.Scheme,
	name string,
	selector labels.Set,
	pingerBuilder func(h maykonfluxcidevv1alpha1.HostCoreSpec) conn.Pinger,
) Reconciler {
	return &genericHostHealthcheckerReconciler[O]{
		Client:        cli,
		Scheme:        scheme,
		Name:          name,
		Selector:      selector,
		PingerBuilder: pingerBuilder,
	}
}

// genericHostHealthcheckerReconciler reconciles a GenericHost object
type genericHostHealthcheckerReconciler[O GenericHost] struct {
	client.Client
	Scheme *runtime.Scheme

	Name          string
	Selector      labels.Set
	PingerBuilder func(h maykonfluxcidevv1alpha1.HostCoreSpec) conn.Pinger
}

// Reconcile is part of the main kubernetes reconciliation loop which aims to
// move the current state of the cluster closer to the desired state.
func (r *genericHostHealthcheckerReconciler[O]) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	l := logf.FromContext(ctx)
	l.Info("reconciling")

	h := newHost[O]()
	if err := r.Get(ctx, req.NamespacedName, h); err != nil {
		if kerrors.IsNotFound(err) {
			l.Info("Host not found")
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, err
	}

	addrs, errs := []string{}, []error{}
	for _, addr := range h.GetHostCommonStatus().ExternalAddresses {
		p := r.PingerBuilder(h.GetHostCoreSpec())
		if addr, err := p.Ping(ctx, addr, "22"); err != nil {
			errs = append(errs, err)
		} else {
			addrs = append(addrs, addr)
		}
	}

	// log any error pinging SSH port
	if len(errs) > 0 {
		l.Error(errors.Join(errs...), "error pinging SSH")
	}

	// set healthy if at least one external address is available
	hs := h.GetHostCommonStatus()
	hs.State = new(r.nextState(ctx, h, addrs))

	// update heartbeat info in the status
	hs.Heartbeat = maykonfluxcidevv1alpha1.HostCommonStatusHeartbeat{
		LastHeartbeatTime: metav1.Now(),
		Addresses:         addrs,
	}
	h.SetHostCommonStatus(hs)
	if err := r.Status().Update(ctx, h); err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{RequeueAfter: time.Minute}, nil
}

func (r *genericHostHealthcheckerReconciler[O]) nextState(
	ctx context.Context,
	h O,
	addrs []string,
) maykonfluxcidevv1alpha1.HostActualState {
	l := logf.FromContext(ctx)

	hs := h.GetHostCommonStatus()
	isPending := hs.State != nil && *hs.State == maykonfluxcidevv1alpha1.HostActualStatePending

	// at least one address is working
	if len(addrs) > 0 {
		return maykonfluxcidevv1alpha1.HostActualStateReady
	}

	// no addresses are up
	l.Info("no external address ponged to the ping on SSH Port")
	if isPending {
		// keep pending if the host was pending - still initializing
		return maykonfluxcidevv1alpha1.HostActualStatePending
	}
	// move to NotReady otherwise
	return maykonfluxcidevv1alpha1.HostActualStateNotReady
}

// SetupWithManager sets up the controller with the Manager.
// The Healthchecker will reconcile only already initialized Hosts
// labeled with the controller's label, and when Annotations,
// Labels, or Spec are updated.
func (r *genericHostHealthcheckerReconciler[O]) SetupWithManager(mgr ctrl.Manager) error {
	lsp, err := predicate.LabelSelectorPredicate(*metav1.SetAsLabelSelector(r.Selector))
	if err != nil {
		return err
	}

	o := newHost[O]()
	return ctrl.NewControllerManagedBy(mgr).
		For(o,
			builder.WithPredicates(
				lsp,
				predicate.NewPredicateFuncs(func(object client.Object) bool {
					h := object.(O)
					s := h.GetHostCommonStatus().State
					return s != nil && (*s == maykonfluxcidevv1alpha1.HostActualStatePending ||
						*s == maykonfluxcidevv1alpha1.HostActualStateReady ||
						*s == maykonfluxcidevv1alpha1.HostActualStateNotReady)
				}),
				predicate.Or(
					predicate.AnnotationChangedPredicate{},
					predicate.LabelChangedPredicate{},
					// metadata.generation is incremented by the API server
					// when writes are made to the spec
					predicate.GenerationChangedPredicate{},
					// react to status initialization
					predicate.Funcs{
						UpdateFunc: func(e event.TypedUpdateEvent[client.Object]) bool {
							oo, on := e.ObjectOld.(O), e.ObjectNew.(O)
							return oo.GetHostCommonStatus().State == nil &&
								on.GetHostCommonStatus().State != nil &&
								*on.GetHostCommonStatus().State == maykonfluxcidevv1alpha1.HostActualStatePending
						},
					},
				),
			),
		).
		Named(r.Name).
		Complete(r)
}
