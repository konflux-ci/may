package constants

const (
	HostLabel string = "may.konflux-ci.dev/host"

	// PipelineLabel is the Tekton label naming the pipeline a Pod, Claim, or Runner belongs to.
	PipelineLabel string = "tekton.dev/pipeline"

	HostControllerFinalizer string = "may.konflux-ci.dev/host-controller"

	// TenantNamespaceLabelKey is the label key used to mark namespaces as tenant (same as webhook namespaceSelector).
	TenantNamespaceLabelKey string = "konflux-ci.dev/type"
	// TenantNamespaceLabelValue is the value that marks a namespace as a tenant.
	TenantNamespaceLabelValue string = "tenant"
)
