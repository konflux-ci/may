package indexer

import (
	"context"
	"errors"
	"fmt"

	"github.com/go-logr/logr"
	maykonfluxcidevv1alpha1 "github.com/konflux-ci/may/api/v1alpha1"
	"github.com/konflux-ci/may/pkg/claim"
	"github.com/konflux-ci/may/pkg/runner"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

var (
	errRunnerCast = errors.New("runner indexer: can not cast obj to Runner")
	errClaimCast  = errors.New("claim indexer: can not cast obj to Claim")
)

func SetupFieldIndexers(ctx context.Context, fieldIndexer client.FieldIndexer, setupLog logr.Logger) error {
	if err := fieldIndexer.
		IndexField(
			ctx,
			&maykonfluxcidevv1alpha1.Runner{},
			runner.FieldStatusReady,
			func(o client.Object) []string {
				r, ok := o.(*maykonfluxcidevv1alpha1.Runner)
				if !ok {
					panic(errRunnerCast)
				}

				if cr := runner.StatusConditionReadyReason(*r); cr != "" {
					return []string{cr}
				}
				return []string{}
			},
		); err != nil {
		setupLog.Error(err, fmt.Sprintf("unable to set up Runner Indexer for `%s`", runner.FieldStatusReady))
		return err
	}
	if err := fieldIndexer.
		IndexField(
			ctx,
			&maykonfluxcidevv1alpha1.Runner{},
			runner.FieldIsStatusReady,
			func(o client.Object) []string {
				r, ok := o.(*maykonfluxcidevv1alpha1.Runner)
				if !ok {
					panic(errRunnerCast)
				}

				if runner.IsReady(*r) {
					return []string{"true"}
				}
				return []string{"false"}
			},
		); err != nil {
		setupLog.Error(err, fmt.Sprintf("unable to set up Runner Indexer for `%s`", runner.FieldStatusReady))
		return err
	}
	if err := fieldIndexer.
		IndexField(
			ctx,
			&maykonfluxcidevv1alpha1.Runner{},
			runner.FieldSpecInUseBy,
			func(o client.Object) []string {
				r, ok := o.(*maykonfluxcidevv1alpha1.Runner)
				if !ok {
					panic(errRunnerCast)
				}

				if runner.IsReserved(*r) {
					return []string{runner.FieldSpecInUseByValueReserved}
				}
				return []string{runner.FieldSpecInUseByValueNotReserved}
			},
		); err != nil {
		setupLog.Error(err, fmt.Sprintf("unable to set up Runner Indexer for `%s`", runner.FieldSpecInUseBy))
		return err
	}
	if err := fieldIndexer.
		IndexField(
			ctx,
			&maykonfluxcidevv1alpha1.Claim{},
			claim.FieldStatusConditionClaimed,
			func(o client.Object) []string {
				c, ok := o.(*maykonfluxcidevv1alpha1.Claim)
				if !ok {
					panic(errClaimCast)
				}
				reason := claim.ClaimedConditionReason(*c)
				if reason == "" {
					return []string{}
				}
				return []string{reason}
			},
		); err != nil {
		setupLog.Error(err, fmt.Sprintf("unable to set up Claim Indexer for `%s`", claim.FieldStatusConditionClaimed))
		return err
	}
	if err := fieldIndexer.
		IndexField(
			ctx,
			&maykonfluxcidevv1alpha1.Runner{},
			runner.FieldSpecInUseByName,
			func(o client.Object) []string {
				r, ok := o.(*maykonfluxcidevv1alpha1.Runner)
				if !ok {
					panic(errRunnerCast)
				}

				if !runner.IsReserved(*r) {
					return []string{}
				}
				return []string{r.Spec.InUseBy.Name}
			},
		); err != nil {
		setupLog.Error(err, fmt.Sprintf("unable to set up Runner Indexer for `%s`", runner.FieldSpecInUseByName))
		return err
	}
	if err := fieldIndexer.
		IndexField(
			ctx,
			&maykonfluxcidevv1alpha1.Runner{},
			runner.FieldSpecInUseByNamespace,
			func(o client.Object) []string {
				r, ok := o.(*maykonfluxcidevv1alpha1.Runner)
				if !ok {
					panic(errRunnerCast)
				}

				if !runner.IsReserved(*r) {
					return []string{}
				}
				return []string{r.Spec.InUseBy.Namespace}
			},
		); err != nil {
		setupLog.Error(err, fmt.Sprintf("unable to set up Runner Indexer for `%s`", runner.FieldSpecInUseByNamespace))
		return err
	}
	return nil
}
