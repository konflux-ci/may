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
	"errors"
	"fmt"
	"slices"

	"sigs.k8s.io/controller-runtime/pkg/client"
)

type chaosOp string

const (
	opGet          chaosOp = "Get"
	opList         chaosOp = "List"
	opCreate       chaosOp = "Create"
	opUpdate       chaosOp = "Update"
	opPatch        chaosOp = "Patch"
	opDelete       chaosOp = "Delete"
	opStatusUpdate chaosOp = "Status().Update"
)

var knownOps = map[chaosOp]struct{}{
	opGet:          {},
	opList:         {},
	opCreate:       {},
	opUpdate:       {},
	opPatch:        {},
	opDelete:       {},
	opStatusUpdate: {},
}

type chaosCall struct {
	Op       chaosOp
	N        int
	Kind     string
	Key      client.ObjectKey
	Obj      client.Object
	Selector string
}

type chaosLogEntry struct {
	Op       chaosOp
	Kind     string
	Key      client.ObjectKey
	Selector string
	Items    int
	Err      error
}

func mustKnownOp(op chaosOp) {
	if _, ok := knownOps[op]; ok {
		return
	}
	panic(fmt.Sprintf("chaos client: unknown operation %q", string(op)))
}

func mustCallNumber(n int) {
	if n >= 1 {
		return
	}
	panic(fmt.Sprintf("chaos client: call number %d is below 1", n))
}

func mustProbability(p float64) {
	if p >= 0 && p <= 1 {
		return
	}
	panic(fmt.Sprintf("chaos client: probability %v is outside [0,1]", p))
}

type chaosRuleKind int

const (
	ruleNth chaosRuleKind = iota
	ruleEvery
	ruleProbability
)

type chaosRule struct {
	Kind    chaosRuleKind
	Op      chaosOp
	Nth     int
	Prob    float64
	Match   func(call chaosCall) bool
	Err     error
	Lost    bool
	matched int
}

func failNth(op chaosOp, n int) chaosRule {
	mustKnownOp(op)
	mustCallNumber(n)
	return chaosRule{Kind: ruleNth, Op: op, Nth: n}
}

func failMatching(op chaosOp, match func(call chaosCall) bool) chaosRule {
	mustKnownOp(op)
	return chaosRule{Kind: ruleEvery, Op: op, Match: match}
}

func failWithProbability(op chaosOp, p float64) chaosRule {
	mustKnownOp(op)
	mustProbability(p)
	return chaosRule{Kind: ruleProbability, Op: op, Prob: p}
}

func (r chaosRule) matching(match func(call chaosCall) bool) chaosRule {
	r.Match = match
	return r
}

func (r chaosRule) withError(err error) chaosRule {
	r.Err = err
	return r
}

func (r chaosRule) lostAck() chaosRule {
	r.Lost = true
	return r
}

func matchName(name string) func(call chaosCall) bool {
	return func(call chaosCall) bool { return call.Key.Name == name }
}

type chaosHook struct {
	Op    chaosOp
	Nth   int
	After bool
	Run   func(call chaosCall)
}

func beforeNth(op chaosOp, n int, run func(call chaosCall)) chaosHook {
	mustKnownOp(op)
	mustCallNumber(n)
	return chaosHook{Op: op, Nth: n, Run: run}
}

func afterNth(op chaosOp, n int, run func(call chaosCall)) chaosHook {
	mustKnownOp(op)
	mustCallNumber(n)
	return chaosHook{Op: op, Nth: n, After: true, Run: run}
}

func (cc *ChaosClient) AddRule(r chaosRule) {
	cc.mu.Lock()
	defer cc.mu.Unlock()
	cc.rules = append(cc.rules, &r)
}

func (cc *ChaosClient) AddHook(h chaosHook) {
	cc.mu.Lock()
	defer cc.mu.Unlock()
	cc.hooks = append(cc.hooks, h)
}

// evalRules walks the registered rules in order for the call's operation,
// applying the name predicate and the Nth or probability condition. It returns
// whether the matching rule is a lost-acknowledgement rule together with the
// error to inject. The first matching rule wins; a later failNth rule does not
// count calls an earlier rule pre-empted.
func (cc *ChaosClient) evalRules(call chaosCall) (lost bool, err error) {
	for _, r := range cc.rules {
		if r.Op != call.Op {
			continue
		}
		if r.Match != nil && !r.Match(call) {
			continue
		}
		if r.Kind == ruleNth {
			r.matched++
			if r.matched != r.Nth {
				continue
			}
		}
		if r.Kind == ruleProbability && cc.faultRnd.Float64() >= r.Prob {
			continue
		}
		if r.Err != nil {
			return r.Lost, r.Err
		}
		return r.Lost, errors.New(injectedErrorMessage(call))
	}
	return false, nil
}

func (cc *ChaosClient) hooksFor(call chaosCall) (before, after []chaosHook) {
	for _, h := range cc.hooks {
		if h.Op != call.Op || h.Nth != call.N {
			continue
		}
		if h.After {
			after = append(after, h)
		} else {
			before = append(before, h)
		}
	}
	return before, after
}

type chaosDecision struct {
	Call   chaosCall
	Err    error
	Lost   bool
	Before []chaosHook
	After  []chaosHook
}

func (cc *ChaosClient) prepare(call chaosCall) chaosDecision {
	cc.mu.Lock()
	defer cc.mu.Unlock()
	cc.counts[call.Op]++
	call.N = cc.counts[call.Op]
	lost, injected := cc.evalRules(call)
	before, after := cc.hooksFor(call)
	return chaosDecision{Call: call, Err: injected, Lost: lost, Before: before, After: after}
}

func (cc *ChaosClient) recordCall(call chaosCall, items int, err error) {
	cc.mu.Lock()
	defer cc.mu.Unlock()
	cc.callLog = append(cc.callLog, chaosLogEntry{
		Op: call.Op, Kind: call.Kind, Key: call.Key, Selector: call.Selector, Items: items, Err: err,
	})
}

func (cc *ChaosClient) Calls() []chaosLogEntry {
	cc.mu.Lock()
	defer cc.mu.Unlock()
	return slices.Clone(cc.callLog)
}

// do executes a single ChaosClient operation with fault injection and hook support.
// It checks ctx before prepare, runs before-hooks, re-checks ctx to avoid persisting
// writes when a before-hook canceled the context, then invokes the live operation
// (or skips it on non-lost injected error), records the call, runs after-hooks, and
// returns the resulting error.
func (cc *ChaosClient) do(ctx context.Context, call chaosCall, invoke func() (int, error)) error {
	if err := ctx.Err(); err != nil {
		cc.recordCall(call, 0, err)
		return err
	}
	decision := cc.prepare(call)
	for _, h := range decision.Before {
		h.Run(decision.Call)
	}
	// Abort before any live write when a before-hook canceled the context.
	if err := ctx.Err(); err != nil {
		cc.recordCall(decision.Call, 0, err)
		return err
	}
	items, err := 0, decision.Err
	if decision.Err == nil || decision.Lost {
		items, err = invoke()
	}
	if decision.Lost && err == nil {
		err = decision.Err
	}
	cc.recordCall(decision.Call, items, err)
	for _, h := range decision.After {
		h.Run(decision.Call)
	}
	return err
}
