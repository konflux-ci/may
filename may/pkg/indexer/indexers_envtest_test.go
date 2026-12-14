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

package indexer

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/go-logr/logr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"

	maykonfluxcidevv1alpha1 "github.com/konflux-ci/may/api/v1alpha1"
	"github.com/konflux-ci/may/pkg/claim"
	"github.com/konflux-ci/may/pkg/runner"
)

// These specs exercise the field indexers through a cache-backed client prepared by envtest,
// the same wiring as production (mgr.GetFieldIndexer() with a cached Reader). The unit specs
// in indexers_test.go cover registration and failure behavior; these specs cover the
// fieldSelector list behavior that only exists once the informer has applied the index to the store.
//
// The envtest group is labeled "envtest" and runs in an Ordered container whose BeforeAll
// owns the control plane, so the unit specs run without control-plane binaries:
//
//	go test ./pkg/indexer -args -ginkgo.label-filter='!envtest'
//
// An unfiltered run executes both groups and requires envtest assets for the cache-backed
// specs: via 'make test' (KUBEBUILDER_ASSETS) or a version-selected install under
// bin/k8s located via getFirstFoundEnvTestBinaryDir. Run specs from the package directory,
// as `go test` and IDE test runners do; the CRD path is relative to it.
var (
	testEnv         *envtest.Environment
	cfg             *rest.Config
	k8sClient       client.Client
	k8sClientCache  cache.Cache
	k8sCachedClient client.Client
)

var _ = BeforeSuite(func() {
	logf.SetLogger(zap.New(zap.WriteTo(GinkgoWriter), zap.UseDevMode(true)))
})

var _ = Describe("SetupFieldIndexers with a cache-backed client", Ordered, ContinueOnFailure, Label("envtest"), func() {
	var nsA, nsB *corev1.Namespace

	BeforeAll(func(ctx context.Context) {
		var err error

		Expect(maykonfluxcidevv1alpha1.AddToScheme(scheme.Scheme)).To(Succeed())

		// BinPathFinder uses LookupEnv; an empty KUBEBUILDER_ASSETS would hijack
		// path resolution ("etcd" with no directory), so normalize it away.
		if os.Getenv("KUBEBUILDER_ASSETS") == "" {
			_ = os.Unsetenv("KUBEBUILDER_ASSETS")
		}

		useExistingCluster := false

		testEnv = &envtest.Environment{
			CRDDirectoryPaths:     []string{filepath.Join("..", "..", "config", "crd", "bases")},
			ErrorIfCRDPathMissing: true,
			// Never write fixtures to a caller-provided cluster; always stand up a local control plane.
			UseExistingCluster: &useExistingCluster,
		}
		if dir := getFirstFoundEnvTestBinaryDir(); dir != "" {
			testEnv.BinaryAssetsDirectory = dir
		}

		cacheCtx, cacheCancel := context.WithCancel(context.Background())
		var wg sync.WaitGroup
		var cleanupOnce sync.Once
		teardown := func() {
			cacheCancel()
			wg.Wait()
			Expect(testEnv.Stop()).ShouldNot(HaveOccurred())
		}
		// Registered before any setup step can fail, so a failed start still stops the control plane.
		DeferCleanup(func() {
			cleanupOnce.Do(teardown)
		})

		cfg, err = testEnv.Start()
		Expect(err).ShouldNot(HaveOccurred(),
			"envtest failed to start; install the control-plane binaries with `make setup-envtest`, "+
				"or export KUBEBUILDER_ASSETS to a directory holding etcd, kube-apiserver and kubectl")
		Expect(cfg).ShouldNot(BeNil())

		k8sClient, err = client.New(cfg, client.Options{Scheme: scheme.Scheme})
		Expect(err).ShouldNot(HaveOccurred())

		k8sClientCache, err = cache.New(cfg, cache.Options{Scheme: scheme.Scheme})
		Expect(err).ShouldNot(HaveOccurred())
		Expect(SetupFieldIndexers(ctx, k8sClientCache, logr.Discard())).Should(Succeed())

		k8sCachedClient, err = client.New(cfg, client.Options{
			Scheme: scheme.Scheme,
			Cache: &client.CacheOptions{
				Reader: k8sClientCache,
			},
		})
		Expect(err).ShouldNot(HaveOccurred())
		Expect(k8sCachedClient).ShouldNot(BeNil())

		wg.Go(func() {
			defer GinkgoRecover()
			Expect(k8sClientCache.Start(cacheCtx)).Should(Or(
				Succeed(),
				MatchError(context.Canceled),
				MatchError(context.DeadlineExceeded),
			))
		})

		Eventually(func(g Gomega) {
			syncCtx, cancel := context.WithTimeout(ctx, time.Minute)
			defer cancel()
			g.Expect(k8sClientCache.WaitForCacheSync(syncCtx)).Should(BeTrue())
		}).WithContext(ctx).WithTimeout(1 * time.Minute).Should(Succeed())

		nsA = &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{GenerateName: "indexer-a-"}}
		nsB = &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{GenerateName: "indexer-b-"}}
		Expect(k8sClient.Create(ctx, nsA)).Should(Succeed())
		Expect(k8sClient.Create(ctx, nsB)).Should(Succeed())

		createRunner(ctx, nsA.Name, "free-ready", metav1.ConditionTrue, runner.ConditionReasonReady, nil)
		createRunner(ctx, nsA.Name, "free-init", metav1.ConditionFalse, runner.ConditionReasonInitializing, nil)
		createRunner(ctx, nsA.Name, "free-cleaning", metav1.ConditionFalse, runner.ConditionReasonCleaning, nil)
		createRunner(ctx, nsA.Name, "free-false-ready", metav1.ConditionFalse, runner.ConditionReasonReady, nil)
		createRunner(ctx, nsA.Name, "free-unknown", metav1.ConditionUnknown, runner.ConditionReasonInitializing, nil)
		createRunner(ctx, nsA.Name, "reserved-a-ns-a", metav1.ConditionTrue, runner.ConditionReasonReady,
			&maykonfluxcidevv1alpha1.ClaimReference{Name: "claim-a", Namespace: nsA.Name})
		createRunner(ctx, nsA.Name, "reserved-a-ns-b", metav1.ConditionTrue, runner.ConditionReasonReady,
			&maykonfluxcidevv1alpha1.ClaimReference{Name: "claim-a", Namespace: nsB.Name})
		createRunner(ctx, nsA.Name, "reserved-b-ns-a", metav1.ConditionTrue, runner.ConditionReasonReady,
			&maykonfluxcidevv1alpha1.ClaimReference{Name: "claim-b", Namespace: nsA.Name})

		createClaim(ctx, nsA.Name, "pending-a", metav1.ConditionFalse, claim.ConditionReasonPending)
		createClaim(ctx, nsA.Name, "scheduled-a", metav1.ConditionTrue, claim.ConditionReasonScheduled)
		createClaim(ctx, nsA.Name, "unclaimable-a", metav1.ConditionFalse, claim.ConditionReasonUnclaimable)
		createClaim(ctx, nsB.Name, "pending-b", metav1.ConditionFalse, claim.ConditionReasonPending)

		// Cross-namespace fixtures: every nsA expectation must fail if the namespace
		// filter is dropped from the cachedRunnerNames list call.
		createRunner(ctx, nsB.Name, "free-ready-ns-b", metav1.ConditionTrue, runner.ConditionReasonReady, nil)
		createRunner(ctx, nsB.Name, "reserved-b-ns-b", metav1.ConditionTrue, runner.ConditionReasonReady,
			&maykonfluxcidevv1alpha1.ClaimReference{Name: "claim-b", Namespace: nsB.Name})
	})

	When("listing free Ready Runners with the scheduler's field selector", func() {
		It("should return only the unreserved Ready Runners", func(ctx context.Context) {
			Eventually(func(g Gomega) {
				g.Expect(cachedRunnerNames(ctx, nsA.Name, client.MatchingFields{
					runner.FieldSpecInUseBy:   runner.FieldSpecInUseByValueNotReserved,
					runner.FieldIsStatusReady: "true",
				})).Should(ConsistOf("free-ready"))
			}).WithContext(ctx).WithTimeout(10 * time.Second).Should(Succeed())
		})
	})

	When("listing reserved Runners by reservation state", func() {
		It("should return every Runner carrying an inUseBy reference", func(ctx context.Context) {
			Eventually(func(g Gomega) {
				g.Expect(cachedRunnerNames(ctx, nsA.Name, client.MatchingFields{
					runner.FieldSpecInUseBy: runner.FieldSpecInUseByValueReserved,
				})).Should(ConsistOf("reserved-a-ns-a", "reserved-a-ns-b", "reserved-b-ns-a"))
			}).WithContext(ctx).WithTimeout(10 * time.Second).Should(Succeed())
		})
	})

	When("listing Runners reserved by a specific Claim", func() {
		It("should scope by both the claim name and the claim namespace", func(ctx context.Context) {
			Eventually(func(g Gomega) {
				g.Expect(cachedRunnerNames(ctx, nsA.Name, client.MatchingFields{
					runner.FieldSpecInUseByName:      "claim-a",
					runner.FieldSpecInUseByNamespace: nsA.Name,
				})).Should(ConsistOf("reserved-a-ns-a"))

				g.Expect(cachedRunnerNames(ctx, nsA.Name, client.MatchingFields{
					runner.FieldSpecInUseByName:      "claim-a",
					runner.FieldSpecInUseByNamespace: nsB.Name,
				})).Should(ConsistOf("reserved-a-ns-b"))

				g.Expect(cachedRunnerNames(ctx, nsA.Name, client.MatchingFields{
					runner.FieldSpecInUseByName:      "claim-b",
					runner.FieldSpecInUseByNamespace: nsA.Name,
				})).Should(ConsistOf("reserved-b-ns-a"))
			}).WithContext(ctx).WithTimeout(10 * time.Second).Should(Succeed())
		})
	})

	When("listing Claims by Claimed reason", func() {
		It("should return the pending Claims in the namespace", func(ctx context.Context) {
			Eventually(func(g Gomega) {
				g.Expect(cachedClaimKeysInNamespace(ctx, nsA.Name, client.MatchingFields{
					claim.FieldStatusConditionClaimed: claim.ConditionReasonPending,
				})).Should(ConsistOf(nsA.Name + "/pending-a"))
			}).WithContext(ctx).WithTimeout(10 * time.Second).Should(Succeed())
		})

		It("should return the scheduled Claims in the namespace", func(ctx context.Context) {
			Eventually(func(g Gomega) {
				g.Expect(cachedClaimKeysInNamespace(ctx, nsA.Name, client.MatchingFields{
					claim.FieldStatusConditionClaimed: claim.ConditionReasonScheduled,
				})).Should(ConsistOf(nsA.Name + "/scheduled-a"))
			}).WithContext(ctx).WithTimeout(10 * time.Second).Should(Succeed())
		})

		It("should return the unclaimable Claims in the namespace", func(ctx context.Context) {
			Eventually(func(g Gomega) {
				g.Expect(cachedClaimKeysInNamespace(ctx, nsA.Name, client.MatchingFields{
					claim.FieldStatusConditionClaimed: claim.ConditionReasonUnclaimable,
				})).Should(ConsistOf(nsA.Name + "/unclaimable-a"))
			}).WithContext(ctx).WithTimeout(10 * time.Second).Should(Succeed())
		})

		It("should return the pending Claims across all namespaces", func(ctx context.Context) {
			namespaces := []string{nsA.Name, nsB.Name}
			Eventually(func(g Gomega) {
				g.Expect(cachedClaimKeysInNamespaces(ctx, namespaces, client.MatchingFields{
					claim.FieldStatusConditionClaimed: claim.ConditionReasonPending,
				})).Should(ConsistOf(nsA.Name+"/pending-a", nsB.Name+"/pending-b"))
			}).WithContext(ctx).WithTimeout(10 * time.Second).Should(Succeed())
		})
	})

	When("listing Runners by Ready condition reason", func() {
		It("should map the reason, not the condition status", func(ctx context.Context) {
			Eventually(func(g Gomega) {
				g.Expect(cachedRunnerNames(ctx, nsA.Name, client.MatchingFields{
					runner.FieldStatusReady: runner.ConditionReasonReady,
				})).Should(ConsistOf("free-ready", "free-false-ready", "reserved-a-ns-a", "reserved-a-ns-b", "reserved-b-ns-a"))

				g.Expect(cachedRunnerNames(ctx, nsA.Name, client.MatchingFields{
					runner.FieldStatusReady: runner.ConditionReasonInitializing,
				})).Should(ConsistOf("free-init", "free-unknown"))

				g.Expect(cachedRunnerNames(ctx, nsA.Name, client.MatchingFields{
					runner.FieldStatusReady: runner.ConditionReasonCleaning,
				})).Should(ConsistOf("free-cleaning"))
			}).WithContext(ctx).WithTimeout(10 * time.Second).Should(Succeed())
		})
	})

	When("listing Runners by the ready boolean", func() {
		It("should treat only a true Ready condition as ready", func(ctx context.Context) {
			Eventually(func(g Gomega) {
				g.Expect(cachedRunnerNames(ctx, nsA.Name, client.MatchingFields{
					runner.FieldIsStatusReady: "true",
				})).Should(ConsistOf("free-ready", "reserved-a-ns-a", "reserved-a-ns-b", "reserved-b-ns-a"))

				g.Expect(cachedRunnerNames(ctx, nsA.Name, client.MatchingFields{
					runner.FieldIsStatusReady: "false",
				})).Should(ConsistOf("free-init", "free-cleaning", "free-unknown", "free-false-ready"))
			}).WithContext(ctx).WithTimeout(10 * time.Second).Should(Succeed())
		})
	})

})

// cachedClaimKeysInNamespaces lists cluster-wide with matchingFields and returns only keys in the requested
// namespaces. The local filter keeps the exact assertion scoped to these specs' fixtures, independent of
// any other objects that may exist in the shared control plane.
func cachedClaimKeysInNamespaces(
	ctx context.Context,
	namespaces []string,
	matchingFields client.MatchingFields,
) []string {
	GinkgoHelper()

	list := &maykonfluxcidevv1alpha1.ClaimList{}
	Expect(k8sCachedClient.List(ctx, list, matchingFields)).Should(Succeed())
	keys := make([]string, 0, len(list.Items))
	for i := range list.Items {
		key := client.ObjectKeyFromObject(&list.Items[i])
		if slices.Contains(namespaces, key.Namespace) {
			keys = append(keys, key.String())
		}
	}
	return keys
}

// createRunner creates a Runner and sets its Ready condition.
func createRunner(
	ctx context.Context,
	namespace, name string,
	status metav1.ConditionStatus,
	reason string,
	inUseBy *maykonfluxcidevv1alpha1.ClaimReference,
) {
	GinkgoHelper()

	r := &maykonfluxcidevv1alpha1.Runner{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
		},
		Spec: maykonfluxcidevv1alpha1.RunnerSpec{
			Flavor:    "amd64",
			Resources: corev1.ResourceList{corev1.ResourceName("cpu"): resource.MustParse("1")},
			InUseBy:   inUseBy,
		},
	}

	Expect(k8sClient.Create(ctx, r)).Should(Succeed())
	waitForCachedRunner(ctx, client.ObjectKeyFromObject(r), "")

	rr := maykonfluxcidevv1alpha1.Runner{}
	Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(r), &rr)).Should(Succeed())
	rr.Status = maykonfluxcidevv1alpha1.RunnerStatus{
		Conditions: []metav1.Condition{{
			Type:               runner.ConditionTypeReady,
			Status:             status,
			Reason:             reason,
			Message:            reason,
			LastTransitionTime: metav1.Now(),
		}},
	}
	Expect(k8sClient.Status().Update(ctx, &rr)).Should(Succeed())
	waitForCachedRunner(ctx, client.ObjectKeyFromObject(&rr), reason)
}

// createClaim creates a Claim and sets its Claimed condition.
func createClaim(
	ctx context.Context,
	namespace, name string,
	status metav1.ConditionStatus,
	reason string,
) {
	GinkgoHelper()

	c := &maykonfluxcidevv1alpha1.Claim{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
		},
		Spec: maykonfluxcidevv1alpha1.ClaimSpec{
			Flavor: "amd64",
			For: maykonfluxcidevv1alpha1.ForReference{
				Name:       "workload",
				Kind:       "Pod",
				APIVersion: "v1",
				UID:        "e2e3a4b5-0000-4000-8000-000000000000",
			},
		},
	}

	Expect(k8sClient.Create(ctx, c)).Should(Succeed())

	cc := maykonfluxcidevv1alpha1.Claim{}
	waitForCachedClaim(ctx, client.ObjectKeyFromObject(c), "")

	Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(c), &cc)).Should(Succeed())
	cc.Status = maykonfluxcidevv1alpha1.ClaimStatus{
		Conditions: []metav1.Condition{{
			Type:               claim.ConditionTypeClaimed,
			Status:             status,
			Reason:             reason,
			Message:            reason,
			LastTransitionTime: metav1.Now(),
		}},
	}
	Expect(k8sClient.Status().Update(ctx, &cc)).Should(Succeed())
	waitForCachedClaim(ctx, client.ObjectKeyFromObject(&cc), reason)
}

// waitForCachedRunner blocks until the cache has observed the Runner with the expected Ready reason.
func waitForCachedRunner(ctx context.Context, key client.ObjectKey, wantReason string) {
	GinkgoHelper()

	Eventually(func(g Gomega) {
		r := &maykonfluxcidevv1alpha1.Runner{}
		g.Expect(k8sCachedClient.Get(ctx, key, r)).Should(Succeed())
		g.Expect(runner.StatusConditionReadyReason(*r)).Should(Equal(wantReason))
	}).WithContext(ctx).WithTimeout(10 * time.Second).Should(Succeed())
}

// waitForCachedClaim blocks until the cache has observed the Claim with the expected Claimed reason.
func waitForCachedClaim(ctx context.Context, key client.ObjectKey, wantReason string) {
	GinkgoHelper()

	Eventually(func(g Gomega) {
		c := &maykonfluxcidevv1alpha1.Claim{}
		g.Expect(k8sCachedClient.Get(ctx, key, c)).Should(Succeed())
		g.Expect(claim.ClaimedConditionReason(*c)).Should(Equal(wantReason))
	}).WithContext(ctx).WithTimeout(10 * time.Second).Should(Succeed())
}

func cachedRunnerNames(ctx context.Context, namespace string, matchingFields client.MatchingFields) []string {
	GinkgoHelper()

	list := &maykonfluxcidevv1alpha1.RunnerList{}
	Expect(k8sCachedClient.List(ctx, list, client.InNamespace(namespace), matchingFields)).Should(Succeed())
	names := make([]string, 0, len(list.Items))
	for i := range list.Items {
		names = append(names, list.Items[i].Name)
	}
	return names
}

// getFirstFoundEnvTestBinaryDir locates the first binary in the specified path.
// ENVTEST-based tests depend on specific binaries, usually located in paths set by
// controller-runtime. When running tests directly (e.g., via an IDE) without using
// Makefile targets, the 'BinaryAssetsDirectory' must be explicitly configured.
//
// This function streamlines the process by finding the required binaries, similar to
// setting the 'KUBEBUILDER_ASSETS' environment variable. To ensure the binaries are
// properly set up, run 'make setup-envtest' beforehand.
func getFirstFoundEnvTestBinaryDir() string {
	basePath := filepath.Join("..", "..", "bin", "k8s")
	entries, err := os.ReadDir(basePath)
	if err != nil {
		logf.Log.Error(err, "Failed to read directory", "path", basePath)
		return ""
	}
	for _, entry := range entries {
		if entry.IsDir() {
			return filepath.Join(basePath, entry.Name())
		}
	}
	return ""
}

func cachedClaimKeysInNamespace(ctx context.Context, namespace string, matchingFields client.MatchingFields) []string {
	GinkgoHelper()

	list := &maykonfluxcidevv1alpha1.ClaimList{}
	listOpts := []client.ListOption{matchingFields}
	if namespace != "" {
		listOpts = append(listOpts, client.InNamespace(namespace))
	}
	Expect(k8sCachedClient.List(ctx, list, listOpts...)).Should(Succeed())
	keys := make([]string, 0, len(list.Items))
	for i := range list.Items {
		keys = append(keys, client.ObjectKeyFromObject(&list.Items[i]).String())
	}
	return keys
}
