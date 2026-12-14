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

package runner

import (
	"github.com/prometheus/client_golang/prometheus"
	"sigs.k8s.io/controller-runtime/pkg/metrics"
)

const (
	metricRunnerSubsystem string = "runner"
	metricRunnerNamespace string = "may"
)

var (
	runnerCleaningFailed = prometheus.NewCounter(prometheus.CounterOpts{
		Namespace: metricRunnerNamespace,
		Subsystem: metricRunnerSubsystem,
		Name:      "cleaning_failed",
		Help:      "Total number of runners whose cleanup hooks failed",
	})

	runnerInitialized = prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: metricRunnerNamespace,
		Subsystem: metricRunnerSubsystem,
		Name:      "initialized",
		Help:      "Total number of runners initialized",
	}, []string{"type", "result"})

	runnerDeleted = prometheus.NewCounter(prometheus.CounterOpts{
		Namespace: metricRunnerNamespace,
		Subsystem: metricRunnerSubsystem,
		Name:      "deleted",
		Help:      "Total number of runners that completed cleanup and were deleted",
	})
)

func init() {
	metrics.Registry.MustRegister(runnerCleaningFailed, runnerInitialized, runnerDeleted)
}
