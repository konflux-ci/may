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
	"slices"

	apimeta "k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// chaosOrder controls how ChaosClient.List orders items returned by the
// underlying reader.
type chaosOrder int

const (
	// orderAsStored preserves the item order returned by the underlying reader.
	orderAsStored chaosOrder = iota
	// orderReversed reverses the slice of items returned by List.
	orderReversed
	// orderShuffled deterministically shuffles List items using ChaosClient's order PRNG.
	orderShuffled
)

const (
	// faultStream is the PCG stream ID for probabilistic fault injection.
	faultStream uint64 = 1
	// orderStream is the PCG stream ID for deterministic List shuffling.
	orderStream uint64 = 2
	// propStream is the PCG stream ID for property-test cluster generation.
	propStream uint64 = 3
	// modelStream is the PCG stream ID for stateful model-test step generation.
	modelStream uint64 = 4
)

// newSeededRand returns a deterministic PCG PRNG seeded from seed and stream so
// fault injection, list shuffling, and generators stay reproducible and isolated.
func newSeededRand(seed int64, stream uint64) *rand.Rand {
	return rand.New(rand.NewPCG(uint64(seed), stream))
}

// reorderList extracts items from list, reorders them in place according to
// order (using source when order is orderShuffled), writes them back, and
// returns the item count.
func reorderList(list client.ObjectList, order chaosOrder, source *rand.Rand) (int, error) {
	items, err := apimeta.ExtractList(list)
	if err != nil {
		return 0, err
	}
	if order == orderAsStored {
		return len(items), nil
	}
	if order == orderReversed {
		slices.Reverse(items)
	}
	if order == orderShuffled && source != nil {
		source.Shuffle(len(items), func(i, j int) {
			items[i], items[j] = items[j], items[i]
		})
	}
	if err := apimeta.SetList(list, items); err != nil {
		return 0, err
	}
	return len(items), nil
}

// listSelector returns the string form of any FieldSelector present in opts, or
// an empty string if none was supplied.
func listSelector(opts []client.ListOption) string {
	listOpts := client.ListOptions{}
	for _, opt := range opts {
		opt.ApplyToList(&listOpts)
	}
	if listOpts.FieldSelector == nil {
		return ""
	}
	return listOpts.FieldSelector.String()
}

// kindOf resolves the Kubernetes Kind of obj via cli's scheme, falling back to
// its Go type name when the object is unregistered.
func kindOf(cli client.Client, obj runtime.Object) string {
	gvk, err := cli.GroupVersionKindFor(obj)
	if err != nil {
		return fmt.Sprintf("%T", obj)
	}
	return gvk.Kind
}

// snapshotObjects lists every prototype in prototypes from src and returns deep
// copies of all items as a flat slice suitable for seeding a twin client.
func snapshotObjects(
	ctx context.Context,
	src client.Reader,
	prototypes []client.ObjectList,
) ([]client.Object, error) {
	out := make([]client.Object, 0, len(prototypes))
	for _, proto := range prototypes {
		list, ok := proto.DeepCopyObject().(client.ObjectList)
		if !ok {
			return nil, fmt.Errorf("chaos client: prototype %T is not a client.ObjectList", proto)
		}
		if err := src.List(ctx, list); err != nil {
			return nil, err
		}
		items, err := apimeta.ExtractList(list)
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			obj, ok := item.DeepCopyObject().(client.Object)
			if !ok {
				return nil, fmt.Errorf("chaos client: snapshot item %T is not a client.Object", item)
			}
			out = append(out, obj)
		}
	}
	return out, nil
}
