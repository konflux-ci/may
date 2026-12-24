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

package scheduler

import (
	"context"
	"maps"

	"github.com/go-logr/logr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/watch"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	maykonfluxcidevv1alpha1 "github.com/konflux-ci/may/api/v1alpha1"
	"github.com/konflux-ci/may/pkg/claim"
	"github.com/konflux-ci/may/pkg/indexer"
	"github.com/konflux-ci/may/pkg/runner"
)

// fieldIndexRegistration is one IndexField call captured by recordingFieldIndexer: the indexed object type,
// the field name, and the extractor function.
type fieldIndexRegistration struct {
	object  client.Object
	field   string
	extract client.IndexerFunc
}

// recordingFieldIndexer implements client.FieldIndexer by recording each IndexField call instead of
// registering it with a cache. The fake client builder offers WithIndex rather than a FieldIndexer, so
// newFakeClient hands this recorder to indexer.SetupFieldIndexers and then replays the captured registrations
// through WithIndex. The fake therefore evaluates the same field selectors with the same extractor functions as
// production, and a change to the production index set reaches these specs without editing this file.
// It performs no validation or de-duplication.
type recordingFieldIndexer struct {
	registrations []fieldIndexRegistration
}

// IndexField appends the registration to f.registrations and always returns nil. The context is ignored.
func (f *recordingFieldIndexer) IndexField(
	_ context.Context, object client.Object, field string, extract client.IndexerFunc,
) error {
	f.registrations = append(f.registrations, fieldIndexRegistration{
		object:  object,
		field:   field,
		extract: extract,
	})
	return nil
}

// callCounts holds one counter per client method that callRecorder intercepts, named after the matching
// interceptor.Funcs field. The type is comparable, so a spec can assert no calls with Equal(callCounts{}).
type callCounts struct {
	Get               int
	List              int
	Create            int
	Delete            int
	DeleteAllOf       int
	Update            int
	Patch             int
	Apply             int
	Watch             int
	SubResourceGet    int
	SubResourceCreate int
	SubResourceUpdate int
	SubResourcePatch  int
	SubResourceApply  int
}

// writes returns the number of mutating calls: Create, Delete, DeleteAllOf, Update, Patch, Apply and the
// sub-resource Create, Update, Patch and Apply. Get, List, Watch and SubResourceGet are not writes.
func (c callCounts) writes() int {
	return c.Create + c.Delete + c.DeleteAllOf + c.Update + c.Patch + c.Apply + c.SubResourceCreate +
		c.SubResourceUpdate + c.SubResourcePatch + c.SubResourceApply
}

// callRecorder counts the client calls made through the interceptor.Funcs it returns from funcs. It counts a
// call before delegating it, so a call that the wrapped client then fails is still counted. It sees only calls
// made on the client it wraps: calls that another interceptor issues on its own inner client bypass it, as
// does anything done directly on the fake client. Methods that are not interceptable (Scheme, RESTMapper,
// GroupVersionKindFor, IsObjectNamespaced) are not counted. Sub-resource calls such as Status().Update are
// counted under the SubResource* fields.
type callRecorder struct{ counts callCounts }

// funcs returns interceptor.Funcs that increment the matching counter in rec.counts and forward the call
// unchanged to the wrapped client, so results and errors are not altered.
func (rec *callRecorder) funcs() interceptor.Funcs {
	return interceptor.Funcs{
		Get: func(ctx context.Context, cli client.WithWatch, key client.ObjectKey, obj client.Object,
			opts ...client.GetOption) error {
			rec.counts.Get++
			return cli.Get(ctx, key, obj, opts...)
		},
		List: func(ctx context.Context, cli client.WithWatch, list client.ObjectList,
			opts ...client.ListOption) error {
			rec.counts.List++
			return cli.List(ctx, list, opts...)
		},
		Create: func(ctx context.Context, cli client.WithWatch, obj client.Object,
			opts ...client.CreateOption) error {
			rec.counts.Create++
			return cli.Create(ctx, obj, opts...)
		},
		Delete: func(ctx context.Context, cli client.WithWatch, obj client.Object,
			opts ...client.DeleteOption) error {
			rec.counts.Delete++
			return cli.Delete(ctx, obj, opts...)
		},
		DeleteAllOf: func(ctx context.Context, cli client.WithWatch, obj client.Object,
			opts ...client.DeleteAllOfOption) error {
			rec.counts.DeleteAllOf++
			return cli.DeleteAllOf(ctx, obj, opts...)
		},
		Update: func(ctx context.Context, cli client.WithWatch, obj client.Object,
			opts ...client.UpdateOption) error {
			rec.counts.Update++
			return cli.Update(ctx, obj, opts...)
		},
		Patch: func(ctx context.Context, cli client.WithWatch, obj client.Object, patch client.Patch,
			opts ...client.PatchOption) error {
			rec.counts.Patch++
			return cli.Patch(ctx, obj, patch, opts...)
		},
		Apply: func(ctx context.Context, cli client.WithWatch, obj runtime.ApplyConfiguration,
			opts ...client.ApplyOption) error {
			rec.counts.Apply++
			return cli.Apply(ctx, obj, opts...)
		},
		Watch: func(ctx context.Context, cli client.WithWatch, obj client.ObjectList,
			opts ...client.ListOption) (watch.Interface, error) {
			rec.counts.Watch++
			return cli.Watch(ctx, obj, opts...)
		},
		SubResourceGet: func(ctx context.Context, cli client.Client, subResourceName string, obj client.Object,
			subResource client.Object, opts ...client.SubResourceGetOption) error {
			rec.counts.SubResourceGet++
			return cli.SubResource(subResourceName).Get(ctx, obj, subResource, opts...)
		},
		SubResourceCreate: func(ctx context.Context, cli client.Client, subResourceName string, obj client.Object,
			subResource client.Object, opts ...client.SubResourceCreateOption) error {
			rec.counts.SubResourceCreate++
			return cli.SubResource(subResourceName).Create(ctx, obj, subResource, opts...)
		},
		SubResourceUpdate: func(ctx context.Context, cli client.Client, subResourceName string, obj client.Object,
			opts ...client.SubResourceUpdateOption) error {
			rec.counts.SubResourceUpdate++
			return cli.SubResource(subResourceName).Update(ctx, obj, opts...)
		},
		SubResourcePatch: func(ctx context.Context, cli client.Client, subResourceName string, obj client.Object,
			patch client.Patch, opts ...client.SubResourcePatchOption) error {
			rec.counts.SubResourcePatch++
			return cli.SubResource(subResourceName).Patch(ctx, obj, patch, opts...)
		},
		SubResourceApply: func(ctx context.Context, cli client.Client, subResourceName string,
			obj runtime.ApplyConfiguration, opts ...client.SubResourceApplyOption) error {
			rec.counts.SubResourceApply++
			return cli.SubResource(subResourceName).Apply(ctx, obj, opts...)
		},
	}
}

// newScheme returns a scheme with the client-go built-in types and the MAY v1alpha1 types registered.
// It fails the spec if either registration fails.
func newScheme() *runtime.Scheme {
	GinkgoHelper()
	sch := runtime.NewScheme()
	Expect(clientgoscheme.AddToScheme(sch)).Should(Succeed())
	Expect(maykonfluxcidevv1alpha1.AddToScheme(sch)).Should(Succeed())
	return sch
}

// newFakeClient returns a controller-runtime fake client seeded with objs and configured like the production
// client for the scheduler's needs.
//
// Field indexes are not copied by hand: indexer.SetupFieldIndexers runs against a recordingFieldIndexer and
// every captured registration is replayed through WithIndex. The scheduler lists Runners with
// client.MatchingFields, and the fake rejects a field selector whose index is not registered.
//
// Claim and Runner are registered with WithStatusSubresource. Without it the fake would treat status as an
// ordinary field; with it Update ignores status changes and only Status().Update writes status, as the API
// server does. Seeded objects keep the status they were created with, so a Runner's Ready condition is
// visible to the is-ready index.
//
// Each call builds an independent client with its own object tracker. The tracker writes resourceVersion "999"
// onto any seeded object that has none, so pass a DeepCopy when the original must stay unchanged. The fake
// returns List results ordered by namespace, then name.
func newFakeClient(ctx context.Context, objs ...client.Object) client.WithWatch {
	GinkgoHelper()
	idx := &recordingFieldIndexer{}
	Expect(indexer.SetupFieldIndexers(ctx, idx, logr.Discard())).Should(Succeed())
	bld := fake.NewClientBuilder().WithScheme(newScheme()).
		WithStatusSubresource(&maykonfluxcidevv1alpha1.Claim{}, &maykonfluxcidevv1alpha1.Runner{}).
		WithObjects(objs...)
	for _, reg := range idx.registrations {
		bld = bld.WithIndex(reg.object, reg.field, reg.extract)
	}
	return bld.Build()
}

// testNamespace is the namespace the specs give to Runners and use to scope the Scheduler.
// testFlavor is the flavor most specs request; newRunner also uses it as the default Runner.Spec.Flavor.
// tektonPipelineLabel is the label key that carries the pipeline name from a Claim to its reserved Runner.
// claimFinalizer is the finalizer the scheduler adds to a reserved Runner.
// The last two are spelled out instead of using constants.PipelineLabel and constants.ClaimControllerFinalizer,
// so the specs fail if either constant changes.
const (
	testNamespace       = "may-system"
	testFlavor          = "arm64"
	tektonPipelineLabel = "tekton.dev/pipeline"
	claimFinalizer      = "may.konflux-ci.dev/reservation-controller"
)

// newClaim returns a Claim in the given namespace requesting flavor. It starts as a pending Claim:
// Claimed=False with reason Pending, no labels, and spec.for naming "<name>-pod". Options are applied in order
// after the defaults. The Claim is not stored anywhere; Schedule receives it by value.
func newClaim(
	name, namespace, flavor string,
	opts ...func(*maykonfluxcidevv1alpha1.Claim),
) maykonfluxcidevv1alpha1.Claim {
	c := maykonfluxcidevv1alpha1.Claim{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Spec: maykonfluxcidevv1alpha1.ClaimSpec{
			For:    maykonfluxcidevv1alpha1.ForReference{Name: name + "-pod"},
			Flavor: flavor,
		},
		Status: maykonfluxcidevv1alpha1.ClaimStatus{
			Conditions: []metav1.Condition{{
				Type:    claim.ConditionTypeClaimed,
				Status:  metav1.ConditionFalse,
				Reason:  claim.ConditionReasonPending,
				Message: "Waiting for a matching runner to become available",
			}},
		},
	}
	for _, opt := range opts {
		opt(&c)
	}
	return c
}

// withClaimPipeline sets the tektonPipelineLabel label on the Claim, creating the label map if needed.
// An empty value is kept as a label that is present with an empty value.
func withClaimPipeline(value string) func(*maykonfluxcidevv1alpha1.Claim) {
	return func(c *maykonfluxcidevv1alpha1.Claim) {
		if c.Labels == nil {
			c.Labels = map[string]string{}
		}
		c.Labels[tektonPipelineLabel] = value
	}
}

// withClaimConditions replaces all status conditions on the Claim. Calling it with no arguments removes the
// default Pending condition, which makes the Claim non-pending.
func withClaimConditions(conditions ...metav1.Condition) func(*maykonfluxcidevv1alpha1.Claim) {
	return func(c *maykonfluxcidevv1alpha1.Claim) {
		c.Status.Conditions = conditions
	}
}

// newRunner returns a free, Ready Runner: Ready=True with reason Ready, no spec.inUseBy, no finalizers and no
// labels. Options are applied in order after the defaults.
//
// Each entry of resourceKeys becomes a spec.resources key with quantity 1. A nil resourceKeys leaves
// spec.resources nil, and an empty non-nil slice produces an empty non-nil list, so both shapes can be tested.
// The quantity is a fixed positive placeholder: the scheduler matches on key presence only and never reads
// the value, so specs create non-matching Runners by changing the keys, not the quantity.
//
// spec.flavor is always testFlavor regardless of resourceKeys. The scheduler does not read spec.flavor;
// use withRunnerFlavor to make it differ.
func newRunner(
	name, namespace string, resourceKeys []string,
	opts ...func(*maykonfluxcidevv1alpha1.Runner),
) maykonfluxcidevv1alpha1.Runner {
	var res corev1.ResourceList
	if resourceKeys != nil {
		res = make(corev1.ResourceList, len(resourceKeys))
		for _, key := range resourceKeys {
			res[corev1.ResourceName(key)] = resource.MustParse("1")
		}
	}
	r := maykonfluxcidevv1alpha1.Runner{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Spec:       maykonfluxcidevv1alpha1.RunnerSpec{Flavor: testFlavor, Resources: res},
		Status: maykonfluxcidevv1alpha1.RunnerStatus{Conditions: []metav1.Condition{{
			Type: runner.ConditionTypeReady, Status: metav1.ConditionTrue,
			Reason: runner.ConditionReasonReady, Message: "Ready",
		}}},
	}
	for _, opt := range opts {
		opt(&r)
	}
	return r
}

// withRunnerReadyCondition replaces all status conditions on the Runner with a single Ready condition that
// has the given status and reason. The condition message is set to the reason.
func withRunnerReadyCondition(
	status metav1.ConditionStatus, reason string,
) func(*maykonfluxcidevv1alpha1.Runner) {
	return func(r *maykonfluxcidevv1alpha1.Runner) {
		r.Status.Conditions = []metav1.Condition{{
			Type: runner.ConditionTypeReady, Status: status, Reason: reason, Message: reason,
		}}
	}
}

// withoutRunnerReadyCondition removes all status conditions from the Runner, so it has no Ready condition and
// the is-ready index reports it as not ready.
func withoutRunnerReadyCondition() func(*maykonfluxcidevv1alpha1.Runner) {
	return func(r *maykonfluxcidevv1alpha1.Runner) {
		r.Status.Conditions = nil
	}
}

// withRunnerReservedFor marks the Runner as reserved for c: it sets spec.inUseBy to the Claim's name and
// namespace, appends claimFinalizer, and copies the Claim's tektonPipelineLabel label when it has one.
// It does not change the Ready condition, so the Runner stays Ready and is excluded from scheduling only
// because it is reserved. Unlike runner.SetInUseBy it does not remove an existing pipeline label when the
// Claim has none, and it appends the finalizer even if it is already present.
func withRunnerReservedFor(c maykonfluxcidevv1alpha1.Claim) func(*maykonfluxcidevv1alpha1.Runner) {
	return func(r *maykonfluxcidevv1alpha1.Runner) {
		r.Spec.InUseBy = &maykonfluxcidevv1alpha1.ClaimReference{Name: c.Name, Namespace: c.Namespace}
		r.Finalizers = append(r.Finalizers, claimFinalizer)
		if value, ok := c.Labels[tektonPipelineLabel]; ok {
			if r.Labels == nil {
				r.Labels = map[string]string{}
			}
			r.Labels[tektonPipelineLabel] = value
		}
	}
}

// withRunnerFlavor sets spec.flavor on the Runner. It leaves spec.resources unchanged, so the Runner still
// matches on its resource keys only.
func withRunnerFlavor(flavor string) func(*maykonfluxcidevv1alpha1.Runner) {
	return func(r *maykonfluxcidevv1alpha1.Runner) {
		r.Spec.Flavor = flavor
	}
}

// withRunnerLabels merges labels into the Runner's labels, creating the map if needed. Existing keys not in
// labels are kept; colliding keys are overwritten.
func withRunnerLabels(labels map[string]string) func(*maykonfluxcidevv1alpha1.Runner) {
	return func(r *maykonfluxcidevv1alpha1.Runner) {
		if r.Labels == nil {
			r.Labels = map[string]string{}
		}
		maps.Copy(r.Labels, labels)
	}
}

// schedulerFixture bundles a Scheduler with the client it uses. cli is the outermost client (call recorder
// over failure-injecting interceptor over fake client); sched was built on it; recorder holds the counters.
type schedulerFixture struct {
	cli      client.WithWatch
	sched    Scheduler
	recorder *callRecorder
}

// newFixture builds a schedulerFixture around a fresh newFakeClient seeded with objs. namespace is passed to
// New and scopes the Scheduler's lists; an empty namespace makes them span all namespaces. funcs injects
// failures; pass interceptor.Funcs{} for none.
//
// The client chain is fake client, then funcs, then the call recorder, so the recorder is outermost. It counts
// every call made through fx.cli, including calls that funcs then fails. It does not count calls that funcs
// makes on its own wrapped client, such as the bump in staleRunnerFuncs. Schedule and the specs' own reads
// (getRunner, reservedRunnerNames) share fx.cli, so those reads are counted too: capture calls() immediately
// after Schedule, before reading state back.
func newFixture(
	ctx context.Context, namespace string, funcs interceptor.Funcs, objs ...client.Object,
) *schedulerFixture {
	rec := &callRecorder{}
	base := newFakeClient(ctx, objs...)
	cli := interceptor.NewClient(interceptor.NewClient(base, funcs), rec.funcs())
	return &schedulerFixture{cli: cli, sched: New(cli, cli.Scheme(), namespace), recorder: rec}
}

// calls returns a copy of the call counts recorded so far.
func (fx *schedulerFixture) calls() callCounts {
	return fx.recorder.counts
}

// getRunner fetches the named Runner through cli and fails the spec if the Get fails. When cli is fx.cli the
// Get is counted by the call recorder.
func getRunner(
	ctx context.Context, cli client.Client, name, namespace string,
) maykonfluxcidevv1alpha1.Runner {
	GinkgoHelper()
	r := maykonfluxcidevv1alpha1.Runner{}
	Expect(cli.Get(ctx, client.ObjectKey{Name: name, Namespace: namespace}, &r)).Should(Succeed())
	return r
}

// reservedRunnerNames returns the names of all Runners, in any namespace, whose spec.inUseBy matches c's name
// and namespace, in the fake client's List order. It lists without selectors, so it does not depend on the
// field indexes, and it ignores the Ready condition and finalizers. When cli is fx.cli the List is counted by
// the call recorder.
func reservedRunnerNames(
	ctx context.Context, cli client.Client, c maykonfluxcidevv1alpha1.Claim,
) []string {
	GinkgoHelper()
	rl := maykonfluxcidevv1alpha1.RunnerList{}
	Expect(cli.List(ctx, &rl)).Should(Succeed())
	names := make([]string, 0, len(rl.Items))
	for _, item := range rl.Items {
		if item.Spec.InUseBy != nil &&
			item.Spec.InUseBy.Name == c.Name &&
			item.Spec.InUseBy.Namespace == c.Namespace {
			names = append(names, item.Name)
		}
	}
	return names
}

// failingListFuncs returns Funcs whose List returns err on the callIndex-th List call (1-based) made on the
// wrapped client and delegates every other List call. The counter lives in the returned closure, so build a
// new Funcs for each fixture. If fewer than callIndex calls happen, nothing fails. Schedule lists twice when
// no Runner is reserved for the Claim: call 1 is the reserved-Runner lookup and call 2 is the free-Runner list.
// Other methods are not intercepted.
func failingListFuncs(callIndex int, err error) interceptor.Funcs {
	seen := 0
	return interceptor.Funcs{
		List: func(
			ctx context.Context, wcli client.WithWatch, list client.ObjectList, opts ...client.ListOption,
		) error {
			seen++
			if seen == callIndex {
				return err
			}
			return wcli.List(ctx, list, opts...)
		},
	}
}

// failingUpdateFuncs returns Funcs whose Update always returns err without reaching the wrapped client, so
// nothing is persisted. Other methods, including Patch and Status().Update, are not intercepted.
func failingUpdateFuncs(err error) interceptor.Funcs {
	return interceptor.Funcs{
		Update: func(
			_ context.Context, _ client.WithWatch, _ client.Object, _ ...client.UpdateOption,
		) error {
			return err
		},
	}
}

// staleBumpAnnotation is the annotation staleRunnerFuncs writes to modify the stored Runner. Specs check for
// it to confirm that the Conflict came from a real concurrent modification.
const staleBumpAnnotation = "may.konflux-ci.dev/stale-bump"

// staleRunnerFuncs returns Funcs that produce a genuine resourceVersion Conflict on the first Update.
// Before forwarding that Update it reads the stored object, adds staleBumpAnnotation and writes it back,
// which advances the stored resourceVersion. The caller's object still carries the older resourceVersion, so
// the fake client rejects the forwarded Update with a Conflict. The first Update also leaves the annotation
// persisted. Later Updates are forwarded unchanged. The bump goes through the wrapped client, so a call
// recorder placed outside these Funcs does not count it.
//
// The rival writer is this very function, which is a bit like hiring the burglar to test the lock. The
// Conflict itself is still the fake client's own work, not a canned error.
func staleRunnerFuncs() interceptor.Funcs {
	bumped := false
	return interceptor.Funcs{
		Update: func(
			ctx context.Context,
			cli client.WithWatch,
			obj client.Object,
			opts ...client.UpdateOption,
		) error {
			if !bumped {
				bumped = true
				stored := maykonfluxcidevv1alpha1.Runner{}
				if err := cli.Get(ctx, client.ObjectKeyFromObject(obj), &stored); err != nil {
					return err
				}
				if stored.Annotations == nil {
					stored.Annotations = map[string]string{}
				}
				stored.Annotations[staleBumpAnnotation] = "1"
				if err := cli.Update(ctx, &stored); err != nil {
					return err
				}
			}
			return cli.Update(ctx, obj, opts...)
		},
	}
}
