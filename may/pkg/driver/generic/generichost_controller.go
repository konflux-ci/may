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
	"fmt"
	"slices"
	"time"

	kerrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	maykonfluxcidevv1alpha1 "github.com/konflux-ci/may/api/v1alpha1"
)

func NewGenericHostReconciler[O GenericHost, E any, T *E](
	cli client.Client,
	scheme *runtime.Scheme,
	name string,
	selector labels.Set,
	clientBuilder ClientBuilder[T],
	finalizer string,
) Reconciler {
	return &genericHostReconciler[O, E, T]{
		Client:        cli,
		Scheme:        scheme,
		Name:          name,
		ClientBuilder: clientBuilder,
		Finalizer:     finalizer,
		Selector:      selector,
	}
}

type Reconciler interface {
	Reconcile(context.Context, ctrl.Request) (ctrl.Result, error)
	SetupWithManager(mgr ctrl.Manager) error
}

// genericHostReconciler reconciles an object implementing the GenericHost interface
type genericHostReconciler[O GenericHost, E any, T *E] struct {
	client.Client
	Scheme *runtime.Scheme

	Name          string
	ClientBuilder ClientBuilder[T]
	Finalizer     string
	Selector      labels.Set
}

// Reconcile is part of the main kubernetes reconciliation loop which aims to
// move the current state of the cluster closer to the desired state.
func (r *genericHostReconciler[O, E, T]) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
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

	// if resource is getting deleted, finalize it
	if !h.GetDeletionTimestamp().IsZero() {
		return r.finalize(ctx, h)
	}

	// add finalizer
	if controllerutil.AddFinalizer(h, r.Finalizer) {
		return ctrl.Result{}, r.Update(ctx, h)
	}

	// initialize state
	st := h.GetHostCommonStatus()
	if st.State == nil {
		l.Info("initializing host's state: Pending")
		st.State = new(maykonfluxcidevv1alpha1.HostActualStatePending)
		h.SetHostCommonStatus(st)
		return ctrl.Result{}, r.Status().Update(ctx, h)
	}

	sp := h.GetHostCoreSpec()
	switch sp.Status {
	case maykonfluxcidevv1alpha1.HostStatusPending:
		return r.ensurePending(ctx, h)
	case maykonfluxcidevv1alpha1.HostStatusReady:
		return r.ensureReady(ctx, h)
	case maykonfluxcidevv1alpha1.HostStatusDrain:
		return ctrl.Result{}, fmt.Errorf("drain status is not yet supported by the generic driver for host %s/%s", h.GetNamespace(), h.GetName())
	default:
		return ctrl.Result{}, nil
	}
}

//nolint:unparam // keeping the error for consistency
func (r *genericHostReconciler[O, E, T]) ensurePending(
	ctx context.Context,
	h O,
) (ctrl.Result, error) {
	l := logf.FromContext(ctx)

	st := h.GetHostCommonStatus()
	switch *st.State {
	case maykonfluxcidevv1alpha1.HostActualStatePending:
		l.Info("host is already in Pending state: doing nothing")
		// no-op
		return ctrl.Result{}, nil
	default:
		sp := h.GetHostCoreSpec()
		l.Info("host can not be moved back to Pending state", "requested-state", sp.Status)
		return ctrl.Result{}, nil
	}
}

func (r *genericHostReconciler[O, E, T]) ensureReady(ctx context.Context, h O) (ctrl.Result, error) {
	l := logf.FromContext(ctx)

	st := h.GetHostCommonStatus()
	switch *st.State {
	case maykonfluxcidevv1alpha1.HostActualStatePending:
		sp := h.GetHostCoreSpec()
		piCli, err := r.ClientBuilder(ctx, r.Client, h.GetName(), h.GetNamespace(), sp)
		if err != nil {
			return ctrl.Result{}, err
		}

		addrs, found, err := piCli.GetExternalIPs(ctx)
		if err != nil {
			return ctrl.Result{}, err
		}

		if !found {
			// CreateInstance must be idempotent: we requeue and may call it again
			// until GetExternalIPs reports the instance as found.
			l.Info("creating the Instance and requeueing")
			if err := piCli.CreateInstance(ctx); err != nil {
				return ctrl.Result{}, err
			}
			return ctrl.Result{RequeueAfter: 10 * time.Second}, nil
		}

		if len(addrs) == 0 {
			return ctrl.Result{RequeueAfter: 5 * time.Second}, nil
		}

		slices.Sort(addrs)
		st := h.GetHostCommonStatus()
		if !slices.Equal(st.ExternalAddresses, addrs) {
			st.ExternalAddresses = addrs
			h.SetHostCommonStatus(st)
			return ctrl.Result{}, r.Status().Update(ctx, h)
		}

		// The healthchecker will move the Host to the Healthy state
		return ctrl.Result{}, nil

	default:
		l.Info("Host already initialized, nothing to do")
		return ctrl.Result{}, nil
	}
}

// finalize deletes the cloud instance as soon as the host is marked for deletion,
// then removes this reconciler's finalizer once DeleteInstance reports gone.
//
// This is intentionally delete-first: the instance may be torn down before other
// controllers (for example the MAY host provisioner) finish runner cleanup. The
// host can become unreachable while runners or cleanup hooks are still running.
// Drain-then-delete must be coordinated outside this controller.
func (r *genericHostReconciler[O, E, T]) finalize(ctx context.Context, h O) (ctrl.Result, error) {
	l := logf.FromContext(ctx).WithValues("phase", "finalize")

	// skip if the resource was already finalized
	if !controllerutil.ContainsFinalizer(h, r.Finalizer) {
		return ctrl.Result{}, nil
	}

	l.Info("checking if the Host exists")
	sp := h.GetHostCoreSpec()
	piCli, err := r.ClientBuilder(ctx, r.Client, h.GetName(), h.GetNamespace(), sp)
	if err != nil {
		return ctrl.Result{}, err
	}
	_, gone, err := piCli.DeleteInstance(ctx)
	switch {
	case err != nil:
		return ctrl.Result{}, err
	case !gone:
		l.Info("instance is not gone, checking again in 1 minute")
		return ctrl.Result{RequeueAfter: 1 * time.Minute}, nil
	case controllerutil.RemoveFinalizer(h, r.Finalizer):
		l.Info("instance is gone, removing the finalizer")
		return ctrl.Result{}, r.Update(ctx, h)
	default:
		return ctrl.Result{}, nil
	}
}

// SetupWithManager sets up the controller with the Manager.
func (r *genericHostReconciler[O, E, T]) SetupWithManager(mgr ctrl.Manager) error {
	lsp, err := predicate.LabelSelectorPredicate(*metav1.SetAsLabelSelector(r.Selector))
	if err != nil {
		return err
	}

	o := newHost[O]()
	return ctrl.NewControllerManagedBy(mgr).
		For(o, builder.WithPredicates(lsp)).
		Named(r.Name).
		Complete(r)
}
