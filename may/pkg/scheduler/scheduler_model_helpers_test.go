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
	"maps"
	"slices"
	"strings"

	"github.com/konflux-ci/may/pkg/runner"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	maykonfluxcidevv1alpha1 "github.com/konflux-ci/may/api/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type modelRunner struct {
	Ready   bool
	Flavors []string
	InUseBy string
}

type modelState struct {
	Runners map[string]modelRunner
	Claims  map[string]maykonfluxcidevv1alpha1.Claim
	NextID  int
}

type modelOpKind int

const (
	opAddRunner modelOpKind = iota
	opFlipReady
	opDeleteRunner
	opNewClaim
	opScheduleClaim
	opReleaseClaim
)

const modelOpCount = int(opReleaseClaim) + 1

type modelOp struct {
	Kind       modelOpKind
	RunnerName string
	ClaimName  string
	Flavor     string
	Conditions []metav1.Condition
}

type modelErrClass int

const (
	errNone modelErrClass = iota
	errNoRunner
	errNoFlavor
	errNotSchedulable
)

type modelExpectation struct {
	Eligible []string
	ErrClass modelErrClass
}

type modelOutcome struct {
	RunnerName string
	Err        error
}

func newModelState() *modelState {
	return &modelState{Runners: map[string]modelRunner{}, Claims: map[string]maykonfluxcidevv1alpha1.Claim{}}
}

func (st *modelState) runnerNames() []string {
	names := slices.Collect(maps.Keys(st.Runners))
	slices.Sort(names)
	return names
}

func (st *modelState) claimNames() []string {
	names := slices.Collect(maps.Keys(st.Claims))
	slices.Sort(names)
	return names
}

func (st *modelState) reservedFor(claimName string) string {
	for _, name := range st.runnerNames() {
		if st.Runners[name].InUseBy == claimName {
			return name
		}
	}
	return ""
}

func (st *modelState) modelFreeReady() []string {
	names := []string{}
	for _, name := range st.runnerNames() {
		r := st.Runners[name]
		if r.Ready && r.InUseBy == "" {
			names = append(names, name)
		}
	}
	return names
}

func (st *modelState) modelEligible(flavor string) []string {
	names := []string{}
	for _, name := range st.modelFreeReady() {
		if slices.Contains(st.Runners[name].Flavors, flavor) {
			names = append(names, name)
		}
	}
	return names
}

func nextModelOp(ch propChooser, st *modelState) modelOp {
	kind := modelOpKind(ch.choose(modelOpCount))
	if (kind == opFlipReady || kind == opDeleteRunner) && len(st.Runners) == 0 {
		kind = opAddRunner
	}
	if (kind == opScheduleClaim || kind == opReleaseClaim) && len(st.Claims) == 0 {
		kind = opNewClaim
	}
	op := modelOp{
		Kind: kind, Flavor: propResourceKeys[ch.choose(len(propResourceKeys))],
		RunnerName: pickName(ch, st.runnerNames()), ClaimName: pickName(ch, st.claimNames()),
	}
	if kind == opAddRunner {
		st.NextID++
		op.RunnerName = fmt.Sprintf("runner-%03d", st.NextID)
	}
	if kind == opNewClaim {
		st.NextID++
		op.ClaimName = fmt.Sprintf("claim-%03d", st.NextID)
		op.Conditions = claimConditions(ch)
	}
	return op
}

func expectFromModel(st *modelState, op modelOp) modelExpectation {
	if op.Kind != opScheduleClaim {
		return modelExpectation{ErrClass: errNone}
	}
	c := st.Claims[op.ClaimName]
	if !rawClaimPending(c) {
		return modelExpectation{ErrClass: errNotSchedulable}
	}
	if held := st.reservedFor(op.ClaimName); held != "" {
		return modelExpectation{Eligible: []string{held}, ErrClass: errNone}
	}
	if len(st.modelFreeReady()) == 0 {
		return modelExpectation{ErrClass: errNoRunner}
	}
	eligible := st.modelEligible(c.Spec.Flavor)
	if len(eligible) == 0 {
		return modelExpectation{ErrClass: errNoFlavor}
	}
	return modelExpectation{Eligible: eligible, ErrClass: errNone}
}

func applyToModel(st *modelState, op modelOp, out modelOutcome) {
	switch op.Kind {
	case opAddRunner:
		st.Runners[op.RunnerName] = modelRunner{Ready: true, Flavors: []string{op.Flavor}}
	case opFlipReady:
		r := st.Runners[op.RunnerName]
		r.Ready = !r.Ready
		st.Runners[op.RunnerName] = r
	case opDeleteRunner:
		delete(st.Runners, op.RunnerName)
	case opNewClaim:
		st.Claims[op.ClaimName] = newClaim(op.ClaimName, testNamespace, op.Flavor,
			withClaimConditions(op.Conditions...))
	case opScheduleClaim:
		if out.RunnerName != "" {
			r := st.Runners[out.RunnerName]
			r.InUseBy = op.ClaimName
			st.Runners[out.RunnerName] = r
		}
	case opReleaseClaim:
		if name := st.reservedFor(op.ClaimName); name != "" {
			delete(st.Runners, name)
		}
	}
}

func applyToCluster(ctx context.Context, fx *chaosFixture, st *modelState, op modelOp) (modelOutcome, error) {
	switch op.Kind {
	case opAddRunner:
		r := newRunner(op.RunnerName, testNamespace, []string{op.Flavor})
		return modelOutcome{}, fx.live.Create(ctx, &r)
	case opFlipReady:
		return modelOutcome{}, flipRunnerReady(ctx, fx.live, op.RunnerName)
	case opDeleteRunner:
		return modelOutcome{}, releaseRunner(ctx, fx.live, op.RunnerName, testNamespace)
	case opNewClaim:
		return modelOutcome{}, nil
	case opScheduleClaim:
		r, err := fx.sched.Schedule(ctx, st.Claims[op.ClaimName])
		name := ""
		if r != nil {
			name = r.Name
		}
		return modelOutcome{RunnerName: name, Err: err}, nil
	case opReleaseClaim:
		name := st.reservedFor(op.ClaimName)
		if name == "" {
			return modelOutcome{}, nil
		}
		return modelOutcome{}, releaseRunner(ctx, fx.live, name, testNamespace)
	}
	return modelOutcome{}, fmt.Errorf("model: unknown operation kind %d", op.Kind)
}

func flipRunnerReady(ctx context.Context, cli client.Client, name string) error {
	r := maykonfluxcidevv1alpha1.Runner{}
	if err := cli.Get(ctx, client.ObjectKey{Name: name, Namespace: testNamespace}, &r); err != nil {
		return err
	}
	if rawRunnerReady(r) {
		withRunnerReadyCondition(metav1.ConditionFalse, runner.ConditionReasonCleaning)(&r)
	} else {
		withRunnerReadyCondition(metav1.ConditionTrue, runner.ConditionReasonReady)(&r)
	}
	return cli.Status().Update(ctx, &r)
}

func releaseRunner(ctx context.Context, cli client.Client, name, namespace string) error {
	r := maykonfluxcidevv1alpha1.Runner{}
	if err := cli.Get(ctx, client.ObjectKey{Name: name, Namespace: namespace}, &r); err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	r.Finalizers = nil
	if err := cli.Update(ctx, &r); err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	if err := cli.Delete(ctx, &r); err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	return nil
}

var modelOpNames = map[modelOpKind]string{
	opAddRunner:     "addRunner",
	opFlipReady:     "flipReady",
	opDeleteRunner:  "deleteRunner",
	opNewClaim:      "newClaim",
	opScheduleClaim: "scheduleClaim",
	opReleaseClaim:  "releaseClaim",
}

func formatOpHistory(ops []modelOp) string {
	var b strings.Builder
	for i, op := range ops {
		fmt.Fprintf(&b, "%3d %s runner=%q claim=%q flavor=%q\n",
			i, modelOpNames[op.Kind], op.RunnerName, op.ClaimName, op.Flavor)
	}
	return b.String()
}

func (st *modelState) modelReservations() map[string][]string {
	out := map[string][]string{}
	for _, name := range st.runnerNames() {
		r := st.Runners[name]
		if r.InUseBy == "" {
			continue
		}
		key := testNamespace + "/" + r.InUseBy
		out[key] = append(out[key], name)
	}
	for key := range out {
		slices.Sort(out[key])
	}
	return out
}
