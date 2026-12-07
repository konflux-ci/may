package unitutils

import (
	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	maykonfluxcidevv1alpha1 "github.com/konflux-ci/may/api/v1alpha1"
)

var defaultScheme = newDefaultScheme()

func newDefaultScheme() *runtime.Scheme {
	s := runtime.NewScheme()
	utilruntime.Must(clientgoscheme.AddToScheme(s))
	utilruntime.Must(maykonfluxcidevv1alpha1.AddToScheme(s))
	return s
}

// Scheme returns the scheme shared by the default fake client. It is
// initialized once and must not be modified; pass WithScheme to use a
// different scheme.
func Scheme() *runtime.Scheme {
	return defaultScheme
}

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

// WithScheme replaces the default scheme. The scheme must register the MAY
// API types if the client relies on the default status subresources.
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

// NewFakeClient returns an independent controller-runtime fake client. The
// scheme and status subresources are shared configuration; the object store
// is not. Callers get a fresh client per call, never a singleton.
func NewFakeClient(opts ...Option) client.WithWatch {
	o := &options{scheme: defaultScheme}
	for _, opt := range opts {
		opt(o)
	}

	builder := fake.NewClientBuilder().
		WithScheme(o.scheme).
		WithStatusSubresource(defaultStatusSubresources()...).
		WithObjects(o.objects...)

	if o.interceptors != nil {
		builder = builder.WithInterceptorFuncs(*o.interceptors)
	}
	for _, index := range o.indexes {
		builder = builder.WithIndex(index.Object, index.Field, index.Extract)
	}
	return builder.Build()
}

// defaultStatusSubresources returns the MAY types that use a status
// subresource in the CRDs. Registering them keeps Update from writing status
// and makes Status().Update behave like a real API server.
func defaultStatusSubresources() []client.Object {
	return []client.Object{
		&maykonfluxcidevv1alpha1.Claim{},
		&maykonfluxcidevv1alpha1.Runner{},
		&maykonfluxcidevv1alpha1.DynamicHost{},
		&maykonfluxcidevv1alpha1.DynamicHostAutoscaler{},
		&maykonfluxcidevv1alpha1.StaticHost{},
	}
}
