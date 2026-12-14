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
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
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
// specs: via 'make test' (KUBEBUILDER_ASSETS) or an installed binaries directory under
// <module>/bin/k8s matching the current platform (see envtestBinaryDir). Paths are resolved
// from this file's location, so the suite does not depend on the working directory.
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

var _ = Describe("SetupFieldIndexers with a cache-backed client", Ordered, Label("envtest"), func() {
	var nsA, nsB *corev1.Namespace

	BeforeAll(func(ctx context.Context) {
		var err error

		Expect(maykonfluxcidevv1alpha1.AddToScheme(scheme.Scheme)).To(Succeed())

		useExistingCluster := false

		root, err := moduleRoot()
		if err != nil {
			Fail(err.Error())
		}

		testEnv = &envtest.Environment{
			CRDDirectoryPaths:     []string{filepath.Join(root, "config", "crd", "bases")},
			ErrorIfCRDPathMissing: true,
			// Never write fixtures to a caller-provided cluster; always stand up a local control plane.
			UseExistingCluster: &useExistingCluster,
		}
		switch assets := os.Getenv("KUBEBUILDER_ASSETS"); {
		case assets != "":
			testEnv.BinaryAssetsDirectory = assets
		default:
			// BinPathFinder uses LookupEnv, so an empty KUBEBUILDER_ASSETS would
			// hijack path resolution ("etcd" with no directory); normalize it away.
			_ = os.Unsetenv("KUBEBUILDER_ASSETS")
			// Repo-local binaries are one option; leave BinaryAssetsDirectory empty
			// otherwise so envtest resolves KUBEBUILDER_ASSETS, TEST_ASSET_* or
			// /usr/local/kubebuilder/bin itself.
			if fallback, fallbackErr := envtestBinaryDir(root); fallbackErr == nil {
				testEnv.BinaryAssetsDirectory = fallback
			}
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
		}).WithTimeout(1 * time.Minute).Should(Succeed())
	})

	BeforeEach(func(ctx context.Context) {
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
	})

	When("listing free Ready Runners with the scheduler's field selector", func() {
		It("should return only the unreserved Ready Runners", func(ctx context.Context) {
			Eventually(func(g Gomega) {
				g.Expect(cachedRunnerNames(ctx, nsA.Name, client.MatchingFields{
					runner.FieldSpecInUseBy:   runner.FieldSpecInUseByValueNotReserved,
					runner.FieldIsStatusReady: "true",
				})).Should(ConsistOf("free-ready"))
			}).WithTimeout(10 * time.Second).Should(Succeed())
		})
	})

	When("listing reserved Runners by reservation state", func() {
		It("should return every Runner carrying an inUseBy reference", func(ctx context.Context) {
			Eventually(func(g Gomega) {
				g.Expect(cachedRunnerNames(ctx, nsA.Name, client.MatchingFields{
					runner.FieldSpecInUseBy: runner.FieldSpecInUseByValueReserved,
				})).Should(ConsistOf("reserved-a-ns-a", "reserved-a-ns-b", "reserved-b-ns-a"))
			}).WithTimeout(10 * time.Second).Should(Succeed())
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
			}).WithTimeout(10 * time.Second).Should(Succeed())
		})
	})

	When("listing Claims by Claimed reason", func() {
		It("should return the pending Claims in the namespace", func(ctx context.Context) {
			Eventually(func(g Gomega) {
				g.Expect(cachedClaimNames(ctx, nsA.Name, client.MatchingFields{
					claim.FieldStatusConditionClaimed: claim.ConditionReasonPending,
				})).Should(ConsistOf(nsA.Name + "/pending-a"))
			}).WithTimeout(10 * time.Second).Should(Succeed())
		})

		It("should return the scheduled Claims in the namespace", func(ctx context.Context) {
			Eventually(func(g Gomega) {
				g.Expect(cachedClaimNames(ctx, nsA.Name, client.MatchingFields{
					claim.FieldStatusConditionClaimed: claim.ConditionReasonScheduled,
				})).Should(ConsistOf(nsA.Name + "/scheduled-a"))
			}).WithTimeout(10 * time.Second).Should(Succeed())
		})

		It("should return the unclaimable Claims in the namespace", func(ctx context.Context) {
			Eventually(func(g Gomega) {
				g.Expect(cachedClaimNames(ctx, nsA.Name, client.MatchingFields{
					claim.FieldStatusConditionClaimed: claim.ConditionReasonUnclaimable,
				})).Should(ConsistOf(nsA.Name + "/unclaimable-a"))
			}).WithTimeout(10 * time.Second).Should(Succeed())
		})

		It("should return the pending Claims across all namespaces", func(ctx context.Context) {
			namespaces := []string{nsA.Name, nsB.Name}
			Eventually(func(g Gomega) {
				g.Expect(cachedClaimKeysInNamespaces(ctx, namespaces, client.MatchingFields{
					claim.FieldStatusConditionClaimed: claim.ConditionReasonPending,
				})).Should(ConsistOf(nsA.Name+"/pending-a", nsB.Name+"/pending-b"))
			}).WithTimeout(10 * time.Second).Should(Succeed())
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
			}).WithTimeout(10 * time.Second).Should(Succeed())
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
			}).WithTimeout(10 * time.Second).Should(Succeed())
		})
	})

})

// cachedClaimKeysInNamespaces lists cluster-wide with matchingFields and returns only keys in the requested
// namespaces. The empty namespace exercises the cache's cluster-wide lookup; the local filter keeps the exact
// assertion independent of fixtures left by other specs.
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
	}).WithTimeout(10 * time.Second).Should(Succeed())
}

// waitForCachedClaim blocks until the cache has observed the Claim with the expected Claimed reason.
func waitForCachedClaim(ctx context.Context, key client.ObjectKey, wantReason string) {
	GinkgoHelper()

	Eventually(func(g Gomega) {
		c := &maykonfluxcidevv1alpha1.Claim{}
		g.Expect(k8sCachedClient.Get(ctx, key, c)).Should(Succeed())
		g.Expect(claim.ClaimedConditionReason(*c)).Should(Equal(wantReason))
	}).WithTimeout(10 * time.Second).Should(Succeed())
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

// moduleRoot returns the MAY module directory. It prefers the path of this source file,
// which is independent of the working directory the suite is launched from. A trimpath or
// otherwise rewritten build records a non-absolute file name, in which case it falls back
// to walking upward from the working directory and identifies the checkout by its go.mod
// module path and the CRD directory.
func moduleRoot() (string, error) {
	_, file, _, ok := runtime.Caller(0)
	if ok {
		if root, ok := mayModuleDir(filepath.Join(filepath.Dir(file), "..", "..")); ok {
			return root, nil
		}
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("locate working directory: %w", err)
	}
	for current := cwd; ; current = filepath.Dir(current) {
		if root, ok := mayModuleDir(current); ok {
			return root, nil
		}
		if parent := filepath.Dir(current); parent == current {
			return "", fmt.Errorf(
				"unable to locate the MAY module (module %q with config/crd/bases) from %s or from this file's path %q",
				mayModulePath, cwd, file)
		}
	}
}

// mayModulePath is the module path recorded in the MAY module's go.mod.
const mayModulePath = "github.com/konflux-ci/may"

// mayModuleDir reports whether dir is the MAY module checkout, identified by its go.mod
// module path and the CRD directory, and returns dir in that case.
func mayModuleDir(dir string) (string, bool) {
	contents, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		return "", false
	}
	if !hasModulePath(contents, mayModulePath) {
		return "", false
	}
	info, err := os.Stat(filepath.Join(dir, "config", "crd", "bases"))
	if err != nil || !info.IsDir() {
		return "", false
	}
	return dir, true
}

// hasModulePath reports whether a go.mod declares modulePath as its module line.
func hasModulePath(contents []byte, modulePath string) bool {
	want := "module " + modulePath
	for line := range strings.Lines(string(contents)) {
		if strings.TrimSpace(line) == want {
			return true
		}
	}
	return false
}

// envtestBinaryDir selects the highest-version installed assets directory under
// <module>/bin/k8s matching the current platform. A directory qualifies only when it is
// named <major>.<minor>.<patch>-<os>-<arch> and holds etcd, kube-apiserver and kubectl.
// Explicit KUBEBUILDER_ASSETS takes precedence over this fallback.
func envtestBinaryDir(moduleRootDir string) (string, error) {
	root := filepath.Join(moduleRootDir, "bin", "k8s")
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", fmt.Errorf("read assets directory %s: %w", root, err)
	}

	type candidate struct {
		version [3]int
		name    string
	}
	var candidates []candidate
	suffix := "-" + runtime.GOOS + "-" + runtime.GOARCH
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		version, ok := parseEnvtestDirName(entry.Name(), suffix)
		if !ok {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		if !hasEnvtestBinaries(dir) {
			continue
		}
		candidates = append(candidates, candidate{version: version, name: dir})
	}
	if len(candidates) == 0 {
		return "", fmt.Errorf("no installed envtest assets for %s/%s under %s", runtime.GOOS, runtime.GOARCH, root)
	}
	slices.SortFunc(candidates, func(a, b candidate) int {
		return compareVersions(b.version, a.version)
	})
	return candidates[0].name, nil
}

// parseEnvtestDirName parses a "<major>.<minor>.<patch>-<os>-<arch>" assets directory name.
// The platform suffix must match exactly, so a darwin install is never picked on linux.
func parseEnvtestDirName(name, platformSuffix string) ([3]int, bool) {
	var zero [3]int
	if !strings.HasSuffix(name, platformSuffix) {
		return zero, false
	}
	parts := strings.Split(strings.TrimSuffix(name, platformSuffix), ".")
	if len(parts) != 3 {
		return zero, false
	}
	var version [3]int
	for i, part := range parts {
		v, err := strconv.Atoi(part)
		if err != nil || v < 0 {
			return zero, false
		}
		version[i] = v
	}
	return version, true
}

func compareVersions(a, b [3]int) int {
	for i := range a {
		switch {
		case a[i] > b[i]:
			return 1
		case a[i] < b[i]:
			return -1
		}
	}
	return 0
}

func hasEnvtestBinaries(dir string) bool {
	for _, binary := range []string{"etcd", "kube-apiserver", "kubectl"} {
		path := filepath.Join(dir, binary)
		info, err := os.Stat(path)
		if err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
			return false
		}
	}
	return true
}

func cachedClaimNames(ctx context.Context, namespace string, matchingFields client.MatchingFields) []string {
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
