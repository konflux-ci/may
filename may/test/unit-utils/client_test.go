package unitutils_test

import (
	"context"
	"errors"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	maykonfluxcidevv1alpha1 "github.com/konflux-ci/may/api/v1alpha1"
	unitutils "github.com/konflux-ci/may/test/unit-utils"
)

const (
	testNamespace = "ns"
	testClaimName = "claim"
	inUseByField  = "spec.inUseBy"
)

var _ = Describe("NewFakeClient", func() {
	ctx := context.Background()

	It("uses a scheme that recognizes core and MAY types", func() {
		cli := unitutils.NewFakeClient()

		Expect(cli.Create(ctx, &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: "pod", Namespace: testNamespace},
		})).Should(Succeed())
		Expect(cli.Create(ctx, &maykonfluxcidevv1alpha1.Claim{
			ObjectMeta: metav1.ObjectMeta{Name: testClaimName, Namespace: testNamespace},
		})).Should(Succeed())
	})

	It("binds the default scheme to the client", func() {
		cli := unitutils.NewFakeClient()

		_, _, err := cli.Scheme().ObjectKinds(&maykonfluxcidevv1alpha1.Claim{})
		Expect(err).ShouldNot(HaveOccurred())
		_, _, err = cli.Scheme().ObjectKinds(&corev1.Pod{})
		Expect(err).ShouldNot(HaveOccurred())
	})

	It("returns a fresh default scheme from the helper", func() {
		Expect(unitutils.Scheme()).ShouldNot(BeIdenticalTo(unitutils.Scheme()))
	})

	It("seeds the client with the given objects", func() {
		claim := claimNamed("seeded")
		cli := unitutils.NewFakeClient(unitutils.WithObjects(claim))

		got := &maykonfluxcidevv1alpha1.Claim{}
		Expect(cli.Get(ctx, client.ObjectKeyFromObject(claim), got)).Should(Succeed())
		Expect(got.Name).Should(Equal("seeded"))
	})

	It("returns an independent client on each call", func() {
		claim := claimNamed("only-in-seeded")
		seeded := unitutils.NewFakeClient(unitutils.WithObjects(claim))
		empty := unitutils.NewFakeClient()

		err := empty.Get(ctx, client.ObjectKeyFromObject(claim), &maykonfluxcidevv1alpha1.Claim{})
		Expect(apierrors.IsNotFound(err)).Should(BeTrue())

		Expect(seeded.Get(ctx, client.ObjectKeyFromObject(claim), &maykonfluxcidevv1alpha1.Claim{})).
			Should(Succeed())
	})

	It("gives each client an independent scheme", func() {
		first := unitutils.NewFakeClient()
		widget := &unstructured.Unstructured{}
		widget.SetAPIVersion("example.com/v1")
		widget.SetKind("Widget")
		widget.SetName("widget")
		widget.SetNamespace(testNamespace)
		Expect(first.Create(ctx, widget)).Should(Succeed())

		gvk := widget.GroupVersionKind()
		_, err := first.Scheme().New(gvk)
		Expect(err).ShouldNot(HaveOccurred())

		second := unitutils.NewFakeClient()
		_, err = second.Scheme().New(gvk)
		Expect(err).Should(HaveOccurred())
	})

	It("supports field indexes for List selectors", func() {
		reserved := runnerNamed("reserved")
		reserved.Spec.InUseBy = &maykonfluxcidevv1alpha1.ClaimReference{
			Name:      testClaimName,
			Namespace: testNamespace,
		}
		free := runnerNamed("free")
		cli := unitutils.NewFakeClient(
			unitutils.WithObjects(reserved, free),
			unitutils.WithIndex(&maykonfluxcidevv1alpha1.Runner{}, inUseByField,
				func(o client.Object) []string {
					r := o.(*maykonfluxcidevv1alpha1.Runner)
					if r.Spec.InUseBy == nil {
						return []string{"not-in-use"}
					}
					return []string{"in-use"}
				},
			),
		)

		list := &maykonfluxcidevv1alpha1.RunnerList{}
		Expect(cli.List(ctx, list,
			client.InNamespace(testNamespace),
			client.MatchingFields{inUseByField: "in-use"},
		)).Should(Succeed())
		Expect(list.Items).Should(HaveLen(1))
		Expect(list.Items[0].Name).Should(Equal("reserved"))
	})

	It("injects errors through interceptors", func() {
		sentinel := errors.New("injected error")
		cli := unitutils.NewFakeClient(unitutils.WithInterceptors(interceptor.Funcs{
			Get: func(
				_ context.Context,
				_ client.WithWatch,
				_ client.ObjectKey,
				_ client.Object,
				_ ...client.GetOption,
			) error {
				return sentinel
			},
		}))

		err := cli.Get(ctx, client.ObjectKey{Name: testClaimName, Namespace: testNamespace},
			&maykonfluxcidevv1alpha1.Claim{})
		Expect(err).Should(MatchError(sentinel))
	})

	It("honors a custom scheme that registers the MAY types", func() {
		s := runtime.NewScheme()
		Expect(clientgoscheme.AddToScheme(s)).Should(Succeed())
		Expect(maykonfluxcidevv1alpha1.AddToScheme(s)).Should(Succeed())

		claim := claimNamed("custom-scheme")
		cli := unitutils.NewFakeClient(unitutils.WithScheme(s), unitutils.WithObjects(claim))

		Expect(cli.Scheme()).Should(BeIdenticalTo(s))
		Expect(cli.Get(ctx, client.ObjectKeyFromObject(claim), &maykonfluxcidevv1alpha1.Claim{})).
			Should(Succeed())
	})

	It("supports a core-only custom scheme", func() {
		s := runtime.NewScheme()
		Expect(clientgoscheme.AddToScheme(s)).Should(Succeed())

		cli := unitutils.NewFakeClient(unitutils.WithScheme(s))
		Expect(cli.Scheme()).Should(BeIdenticalTo(s))
		Expect(cli.Create(ctx, &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: "core-pod", Namespace: testNamespace},
		})).Should(Succeed())
	})

	It("applies status-subresource behavior to an aliased MAY kind", func() {
		s := runtime.NewScheme()
		Expect(clientgoscheme.AddToScheme(s)).Should(Succeed())
		Expect(maykonfluxcidevv1alpha1.AddToScheme(s)).Should(Succeed())
		alias := schema.GroupVersionKind{Group: "example.com", Version: "v1", Kind: "ClaimAlias"}
		s.AddKnownTypeWithName(alias, &maykonfluxcidevv1alpha1.Claim{})

		claim := &unstructured.Unstructured{Object: map[string]interface{}{
			"spec": map[string]interface{}{"flavor": "flavor-a"},
		}}
		claim.SetGroupVersionKind(alias)
		claim.SetName("alias-claim")
		claim.SetNamespace(testNamespace)

		cli := unitutils.NewFakeClient(unitutils.WithScheme(s), unitutils.WithObjects(claim))
		key := client.ObjectKeyFromObject(claim)

		read := &unstructured.Unstructured{}
		read.SetGroupVersionKind(alias)
		Expect(cli.Get(ctx, key, read)).Should(Succeed())

		Expect(unstructured.SetNestedField(read.Object, "flavor-b", "spec", "flavor")).Should(Succeed())
		Expect(unstructured.SetNestedSlice(read.Object, []interface{}{
			map[string]interface{}{"type": "Claimed", "status": "True", "reason": "Scheduled"},
		}, "status", "conditions")).Should(Succeed())
		Expect(cli.Update(ctx, read)).Should(Succeed())

		afterUpdate := &unstructured.Unstructured{}
		afterUpdate.SetGroupVersionKind(alias)
		Expect(cli.Get(ctx, key, afterUpdate)).Should(Succeed())
		flavor, found, err := unstructured.NestedString(afterUpdate.Object, "spec", "flavor")
		Expect(err).ShouldNot(HaveOccurred())
		Expect(found).Should(BeTrue())
		Expect(flavor).Should(Equal("flavor-b"))
		_, statusFound, err := unstructured.NestedSlice(afterUpdate.Object, "status", "conditions")
		Expect(err).ShouldNot(HaveOccurred())
		Expect(statusFound).Should(BeFalse(), "Update must not persist status for the alias GVK")

		Expect(unstructured.SetNestedSlice(afterUpdate.Object, []interface{}{
			map[string]interface{}{"type": "Claimed", "status": "True", "reason": "Scheduled"},
		}, "status", "conditions")).Should(Succeed())
		Expect(cli.Status().Update(ctx, afterUpdate)).Should(Succeed())

		afterStatus := &unstructured.Unstructured{}
		afterStatus.SetGroupVersionKind(alias)
		Expect(cli.Get(ctx, key, afterStatus)).Should(Succeed())
		conditions, found, err := unstructured.NestedSlice(afterStatus.Object, "status", "conditions")
		Expect(err).ShouldNot(HaveOccurred())
		Expect(found).Should(BeTrue())
		Expect(conditions).Should(HaveLen(1))
	})

	It("treats status as a subresource for MAY types", func() {
		claim := claimNamed("status")
		claim.Spec.Flavor = "flavor-a"
		cli := unitutils.NewFakeClient(unitutils.WithObjects(claim))

		updated := &maykonfluxcidevv1alpha1.Claim{}
		Expect(cli.Get(ctx, client.ObjectKeyFromObject(claim), updated)).Should(Succeed())
		updated.Spec.Flavor = "flavor-b"
		updated.Status.Conditions = []metav1.Condition{{
			Type:   "Claimed",
			Status: metav1.ConditionTrue,
			Reason: "Scheduled",
		}}
		Expect(cli.Update(ctx, updated)).Should(Succeed())

		afterUpdate := &maykonfluxcidevv1alpha1.Claim{}
		Expect(cli.Get(ctx, client.ObjectKeyFromObject(claim), afterUpdate)).Should(Succeed())
		Expect(afterUpdate.Spec.Flavor).Should(Equal("flavor-b"))
		Expect(afterUpdate.Status.Conditions).Should(BeEmpty(),
			"Update must not write status when a status subresource is registered")

		afterUpdate.Status.Conditions = []metav1.Condition{{
			Type:   "Claimed",
			Status: metav1.ConditionTrue,
			Reason: "Scheduled",
		}}
		Expect(cli.Status().Update(ctx, afterUpdate)).Should(Succeed())

		afterStatus := &maykonfluxcidevv1alpha1.Claim{}
		Expect(cli.Get(ctx, client.ObjectKeyFromObject(claim), afterStatus)).Should(Succeed())
		Expect(afterStatus.Status.Conditions).Should(HaveLen(1))
		Expect(afterStatus.Status.Conditions[0].Reason).Should(Equal("Scheduled"))
	})
})

func claimNamed(name string) *maykonfluxcidevv1alpha1.Claim {
	return &maykonfluxcidevv1alpha1.Claim{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: testNamespace},
	}
}

func runnerNamed(name string) *maykonfluxcidevv1alpha1.Runner {
	return &maykonfluxcidevv1alpha1.Runner{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: testNamespace},
	}
}
