package unitutils

import (
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	maykonfluxcidevv1alpha1 "github.com/konflux-ci/may/api/v1alpha1"
)

func newDefaultScheme() *runtime.Scheme {
	s := runtime.NewScheme()
	utilruntime.Must(clientgoscheme.AddToScheme(s))
	utilruntime.Must(maykonfluxcidevv1alpha1.AddToScheme(s))
	return s
}

// Scheme returns a fresh scheme with the default core and MAY registrations.
// It is not shared with any client; use the client's Scheme() method for the
// scheme bound to a specific fake client.
func Scheme() *runtime.Scheme {
	return newDefaultScheme()
}

// FakeClient is a controller-runtime fake client. Its embedded client
// implements client.WithWatch; call Scheme() to get the scheme bound to the
// client.
type FakeClient struct {
	client.WithWatch
}

var _ client.WithWatch = (*FakeClient)(nil)

// Index is a field index registered on a fake client.
type Index struct {
	Object  client.Object
	Field   string
	Extract client.IndexerFunc
}

type options struct {
	scheme       *runtime.Scheme
	objects      []client.Object
	indexes      []Index
	interceptors *interceptor.Funcs
}

// Option configures NewFakeClient.
type Option func(*options)

// WithScheme replaces the default scheme. Default MAY status subresources are
// registered only for MAY kinds the scheme recognizes.
func WithScheme(s *runtime.Scheme) Option {
	return func(o *options) {
		o.scheme = s
	}
}

// WithObjects seeds the fake client with objs.
func WithObjects(objs ...client.Object) Option {
	return func(o *options) {
		o.objects = append(o.objects, objs...)
	}
}

// WithIndex registers a field index so List calls with MatchingFields work.
func WithIndex(obj client.Object, field string, extract client.IndexerFunc) Option {
	return func(o *options) {
		o.indexes = append(o.indexes, Index{Object: obj, Field: field, Extract: extract})
	}
}

// WithInterceptors installs interceptor.Funcs for error injection and
// targeted behavior overrides.
func WithInterceptors(fns interceptor.Funcs) Option {
	return func(o *options) {
		o.interceptors = &fns
	}
}

// NewFakeClient returns an independent controller-runtime fake client. Each
// call builds a fresh default scheme unless WithScheme is supplied, so parallel
// clients never share mutable scheme state. Use the client's Scheme() method
// for the scheme it uses.
func NewFakeClient(opts ...Option) *FakeClient {
	o := &options{scheme: newDefaultScheme()}
	for _, opt := range opts {
		opt(o)
	}

	builder := fake.NewClientBuilder().
		WithScheme(o.scheme).
		WithStatusSubresource(defaultStatusSubresources(o.scheme)...).
		WithObjects(o.objects...)

	if o.interceptors != nil {
		builder = builder.WithInterceptorFuncs(*o.interceptors)
	}
	for _, index := range o.indexes {
		builder = builder.WithIndex(index.Object, index.Field, index.Extract)
	}
	return &FakeClient{WithWatch: builder.Build()}
}

// defaultStatusSubresources returns status registrations for every GVK of the
// MAY types that the selected scheme recognizes. Each registration is an
// unstructured object with an explicit GVK, so a scheme that registers a MAY
// type under multiple kinds does not make the fake builder's GVK lookup
// ambiguous. Unregistered types are skipped so a core-only scheme works.
func defaultStatusSubresources(s *runtime.Scheme) []client.Object {
	candidates := []client.Object{
		&maykonfluxcidevv1alpha1.Claim{},
		&maykonfluxcidevv1alpha1.Runner{},
		&maykonfluxcidevv1alpha1.DynamicHost{},
		&maykonfluxcidevv1alpha1.DynamicHostAutoscaler{},
		&maykonfluxcidevv1alpha1.StaticHost{},
	}
	registered := make([]client.Object, 0, len(candidates))
	for _, obj := range candidates {
		gvks, _, err := s.ObjectKinds(obj)
		if err != nil {
			continue
		}
		for _, gvk := range gvks {
			u := &unstructured.Unstructured{}
			u.SetGroupVersionKind(gvk)
			registered = append(registered, u)
		}
	}
	return registered
}
