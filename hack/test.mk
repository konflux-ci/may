# Shared unit and e2e test targets for MAY modules.
#
# Include from a module Makefile, invoked from the module directory (CI uses
# working-directory; locally use make -C <module>):
#
#   may/Makefile:       include ../hack/test.mk
#   drivers/*/Makefile: include ../../hack/test.mk
#
# Modules supply KIND_CLUSTER, E2E_TAG (e2e_aws for AWS) and the tool variables
# used below; the commands themselves live here so they cannot drift apart.

E2E_TAG ?= e2e
E2E_TEST_TIMEOUT ?= 30m
E2E_LABEL_FILTER ?=
COVER_MODE ?= atomic
COVERPKG ?= ./...

COVERPKG_FLAG = $(if $(COVERPKG),-coverpkg=$(COVERPKG))

.PHONY: generate-code
generate-code: ## Run go generate on the project.
	@echo go generate ./...
	@PATH=$(LOCALBIN):${PATH} go generate ./...

.PHONY: test
test: manifests generate generate-code fmt vet setup-envtest ## Run unit tests.
	KUBEBUILDER_ASSETS="$(shell "$(ENVTEST)" use $(ENVTEST_K8S_VERSION) --bin-dir "$(LOCALBIN)" -p path)" \
		go test ./... -coverprofile cover.out -covermode $(COVER_MODE) $(COVERPKG_FLAG)

.PHONY: vet-e2e
vet-e2e: ## Run go vet against code with the e2e build tag.
	go vet -tags='$(E2E_TAG)' ./...

.PHONY: setup-test-e2e
setup-test-e2e: ## Set up a Kind cluster for e2e tests if it does not exist
	@command -v $(KIND) >/dev/null 2>&1 || { \
		echo "Kind is not installed. Please install Kind manually."; \
		exit 1; \
	}
	@case "$$($(KIND) get clusters)" in \
		*"$(KIND_CLUSTER)"*) \
			echo "Kind cluster '$(KIND_CLUSTER)' already exists. Skipping creation." ;; \
		*) \
			echo "Creating Kind cluster '$(KIND_CLUSTER)'..."; \
			$(KIND) create cluster --name $(KIND_CLUSTER) ;; \
	esac

.PHONY: cleanup-test-e2e
cleanup-test-e2e: ## Tear down the Kind cluster used for e2e tests
	@$(KIND) delete cluster --name $(KIND_CLUSTER)

# Capture the test status before cleanup so cleanup still runs after a failing
# suite, and preserve the test failure if cleanup also fails.
.PHONY: test-e2e
test-e2e: vet-e2e setup-test-e2e manifests generate fmt vet ## Run the e2e tests. Expected an isolated environment using Kind.
	KIND=$(KIND) KIND_CLUSTER=$(KIND_CLUSTER) go test -tags=$(E2E_TAG) ./test/e2e/ -v -ginkgo.v \
		$(if $(E2E_LABEL_FILTER),-ginkgo.label-filter "$(E2E_LABEL_FILTER)") \
		-timeout "$(E2E_TEST_TIMEOUT)" || status=$$?; \
	$(MAKE) cleanup-test-e2e || cleanup_status=$$?; \
	exit $${status:-$${cleanup_status:-0}}

.PHONY: test-e2e-coverage
test-e2e-coverage: vet-e2e setup-test-e2e manifests generate fmt vet ## Run the e2e tests with coverage. Keeps the cluster when ENABLE_COVERAGE=true.
	KIND=$(KIND) KIND_CLUSTER=$(KIND_CLUSTER) ENABLE_COVERAGE=$(ENABLE_COVERAGE) go test -tags=$(E2E_TAG) ./test/e2e/ -v -ginkgo.v \
		$(if $(E2E_LABEL_FILTER),-ginkgo.label-filter "$(E2E_LABEL_FILTER)") \
		-timeout "$(E2E_TEST_TIMEOUT)" || status=$$?; \
	if [ "$(ENABLE_COVERAGE)" != "true" ]; then $(MAKE) cleanup-test-e2e || cleanup_status=$$?; fi; \
	exit $${status:-$${cleanup_status:-0}}
