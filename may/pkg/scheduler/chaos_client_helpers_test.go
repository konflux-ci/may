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
	"fmt"
	"math/rand/v2"
	"sync"

	apimeta "k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// chaosTwinFactory constructs a fresh fake client populated with mirrored
// snapshot objects for stale-read simulation.
type chaosTwinFactory func(mirrored ...client.Object) client.WithWatch

// chaosConfig configures a ChaosClient's live backend, optional stale-read
// snapshot factory, mirrored list prototypes, and deterministic PRNG seed.
type chaosConfig struct {
	Live    client.WithWatch
	NewTwin chaosTwinFactory
	Mirror  []client.ObjectList
	Seed    int64
}

// ChaosClient decorates a controller-runtime client.WithWatch with fault
// injection, lost-acknowledgement writes, stale-read snapshots, list
// reordering, before/after hooks, and a thread-safe call log.
type ChaosClient struct {
	cfg      chaosConfig
	mu       sync.Mutex
	counts   map[chaosOp]int
	rules    []*chaosRule
	hooks    []chaosHook
	callLog  []chaosLogEntry
	faultRnd *rand.Rand
	orderRnd *rand.Rand
	order    chaosOrder
	stale    bool
	snapshot client.WithWatch
}

// newChaosClient returns a ChaosClient initialized with deterministic fault
// and list-order PRNG streams derived from cfg.Seed.
func newChaosClient(cfg chaosConfig) *ChaosClient {
	return &ChaosClient{
		cfg:      cfg,
		counts:   make(map[chaosOp]int, len(knownOps)),
		faultRnd: newSeededRand(cfg.Seed, faultStream),
		orderRnd: newSeededRand(cfg.Seed, orderStream),
	}
}

// SetStaleReads toggles whether Get and List serve from the last Sync snapshot
// instead of the live client. If no snapshot exists yet, reads still hit live.
// Think of it as an informer cache that took a long lunch and forgot to watch.
func (cc *ChaosClient) SetStaleReads(stale bool) {
	cc.mu.Lock()
	defer cc.mu.Unlock()
	cc.stale = stale
}

// Sync snapshots all configured Mirror list prototypes from the live client
// into a fresh twin client for subsequent stale reads.
func (cc *ChaosClient) Sync(ctx context.Context) error {
	if cc.cfg.NewTwin == nil {
		return fmt.Errorf("chaos client: Sync needs a twin factory")
	}
	mirrored, err := snapshotObjects(ctx, cc.cfg.Live, cc.cfg.Mirror)
	if err != nil {
		return err
	}
	twin := cc.cfg.NewTwin(mirrored...)
	cc.mu.Lock()
	cc.snapshot = twin
	cc.mu.Unlock()
	return nil
}

// reader returns the snapshot twin when stale reads are enabled and a snapshot
// exists; otherwise it returns the live client.
func (cc *ChaosClient) reader() client.Reader {
	cc.mu.Lock()
	defer cc.mu.Unlock()
	if cc.stale && cc.snapshot != nil {
		return cc.snapshot
	}
	return cc.cfg.Live
}

// SetListOrder sets the ordering mode applied to subsequent List responses.
func (cc *ChaosClient) SetListOrder(order chaosOrder) {
	cc.mu.Lock()
	defer cc.mu.Unlock()
	cc.order = order
}

// listOrder returns the active chaosOrder and, when shuffling, a per-call
// deterministic PRNG derived from the client's order stream.
func (cc *ChaosClient) listOrder() (chaosOrder, *rand.Rand) {
	cc.mu.Lock()
	defer cc.mu.Unlock()
	if cc.order != orderShuffled {
		return cc.order, nil
	}
	return orderShuffled, newSeededRand(cc.orderRnd.Int64(), orderStream)
}

// Get retrieves a single object through ChaosClient's fault/hook pipeline,
// reading from the snapshot twin when stale reads are enabled.
func (cc *ChaosClient) Get(
	ctx context.Context,
	key client.ObjectKey,
	obj client.Object,
	opts ...client.GetOption,
) error {
	call := chaosCall{Op: opGet, Kind: kindOf(cc.cfg.Live, obj), Key: key, Obj: obj}
	return cc.do(ctx, call, func() (int, error) {
		return 0, cc.reader().Get(ctx, key, obj, opts...)
	})
}

// List retrieves an object list through ChaosClient's fault/hook pipeline,
// reading from the snapshot twin when stale reads are enabled and applying the
// configured list ordering.
func (cc *ChaosClient) List(
	ctx context.Context,
	list client.ObjectList,
	opts ...client.ListOption,
) error {
	call := chaosCall{Op: opList, Kind: kindOf(cc.cfg.Live, list), Selector: listSelector(opts)}
	return cc.do(ctx, call, func() (int, error) {
		if err := cc.reader().List(ctx, list, opts...); err != nil {
			return 0, err
		}
		order, source := cc.listOrder()
		return reorderList(list, order, source)
	})
}

// Create creates obj on the live client through ChaosClient's fault/hook pipeline.
func (cc *ChaosClient) Create(ctx context.Context, obj client.Object, opts ...client.CreateOption) error {
	call := chaosCall{Op: opCreate, Kind: kindOf(cc.cfg.Live, obj), Key: client.ObjectKeyFromObject(obj), Obj: obj}
	return cc.do(ctx, call, func() (int, error) { return 0, cc.cfg.Live.Create(ctx, obj, opts...) })
}

// Update updates obj on the live client through ChaosClient's fault/hook pipeline.
func (cc *ChaosClient) Update(ctx context.Context, obj client.Object, opts ...client.UpdateOption) error {
	call := chaosCall{Op: opUpdate, Kind: kindOf(cc.cfg.Live, obj), Key: client.ObjectKeyFromObject(obj), Obj: obj}
	return cc.do(ctx, call, func() (int, error) { return 0, cc.cfg.Live.Update(ctx, obj, opts...) })
}

// Patch patches obj on the live client through ChaosClient's fault/hook pipeline.
func (cc *ChaosClient) Patch(
	ctx context.Context,
	obj client.Object,
	patch client.Patch,
	opts ...client.PatchOption,
) error {
	call := chaosCall{Op: opPatch, Kind: kindOf(cc.cfg.Live, obj), Key: client.ObjectKeyFromObject(obj), Obj: obj}
	return cc.do(ctx, call, func() (int, error) { return 0, cc.cfg.Live.Patch(ctx, obj, patch, opts...) })
}

// Delete deletes obj from the live client through ChaosClient's fault/hook pipeline.
func (cc *ChaosClient) Delete(ctx context.Context, obj client.Object, opts ...client.DeleteOption) error {
	call := chaosCall{Op: opDelete, Kind: kindOf(cc.cfg.Live, obj), Key: client.ObjectKeyFromObject(obj), Obj: obj}
	return cc.do(ctx, call, func() (int, error) { return 0, cc.cfg.Live.Delete(ctx, obj, opts...) })
}

// chaosStatusWriter implements client.SubResourceWriter for ChaosClient,
// routing Status().Update through the fault/hook pipeline.
type chaosStatusWriter struct {
	cc *ChaosClient
}

// Update updates obj's status subresource through ChaosClient's fault/hook pipeline.
func (w chaosStatusWriter) Update(
	ctx context.Context,
	obj client.Object,
	opts ...client.SubResourceUpdateOption,
) error {
	call := chaosCall{
		Op:   opStatusUpdate,
		Kind: kindOf(w.cc.cfg.Live, obj),
		Key:  client.ObjectKeyFromObject(obj),
		Obj:  obj,
	}
	return w.cc.do(ctx, call, func() (int, error) {
		return 0, w.cc.cfg.Live.Status().Update(ctx, obj, opts...)
	})
}

// Create delegates status subresource creation directly to the live client.
func (w chaosStatusWriter) Create(
	ctx context.Context,
	obj client.Object,
	subResource client.Object,
	opts ...client.SubResourceCreateOption,
) error {
	return w.cc.cfg.Live.Status().Create(ctx, obj, subResource, opts...)
}

// Patch delegates status subresource patching directly to the live client.
func (w chaosStatusWriter) Patch(
	ctx context.Context,
	obj client.Object,
	patch client.Patch,
	opts ...client.SubResourcePatchOption,
) error {
	return w.cc.cfg.Live.Status().Patch(ctx, obj, patch, opts...)
}

// Apply delegates status subresource server-side apply directly to the live client.
func (w chaosStatusWriter) Apply(
	ctx context.Context,
	obj runtime.ApplyConfiguration,
	opts ...client.SubResourceApplyOption,
) error {
	return w.cc.cfg.Live.Status().Apply(ctx, obj, opts...)
}

// Status returns a SubResourceWriter whose Update method is intercepted by ChaosClient.
func (cc *ChaosClient) Status() client.SubResourceWriter {
	return chaosStatusWriter{cc: cc}
}

// SubResource delegates subresource access directly to the live client.
func (cc *ChaosClient) SubResource(subResource string) client.SubResourceClient {
	return cc.cfg.Live.SubResource(subResource)
}

// DeleteAllOf delegates bulk deletion directly to the live client.
func (cc *ChaosClient) DeleteAllOf(
	ctx context.Context,
	obj client.Object,
	opts ...client.DeleteAllOfOption,
) error {
	return cc.cfg.Live.DeleteAllOf(ctx, obj, opts...)
}

// Apply delegates server-side apply directly to the live client.
func (cc *ChaosClient) Apply(
	ctx context.Context,
	obj runtime.ApplyConfiguration,
	opts ...client.ApplyOption,
) error {
	return cc.cfg.Live.Apply(ctx, obj, opts...)
}

// Scheme returns the live client's runtime.Scheme.
func (cc *ChaosClient) Scheme() *runtime.Scheme {
	return cc.cfg.Live.Scheme()
}

// RESTMapper returns the live client's RESTMapper.
func (cc *ChaosClient) RESTMapper() apimeta.RESTMapper {
	return cc.cfg.Live.RESTMapper()
}

// GroupVersionKindFor delegates GVK resolution to the live client.
func (cc *ChaosClient) GroupVersionKindFor(obj runtime.Object) (schema.GroupVersionKind, error) {
	return cc.cfg.Live.GroupVersionKindFor(obj)
}

// IsObjectNamespaced delegates namespace-scope lookup to the live client.
func (cc *ChaosClient) IsObjectNamespaced(obj runtime.Object) (bool, error) {
	return cc.cfg.Live.IsObjectNamespaced(obj)
}

var _ client.Client = (*ChaosClient)(nil)
