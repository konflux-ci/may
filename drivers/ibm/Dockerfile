# Build the manager binary
FROM registry.access.redhat.com/ubi10/go-toolset@sha256:91eacae433d01c621797f6c07beb86a9ccb4952cf4d839e6c55c71ba2bf2c34e AS builder
ARG TARGETOS
ARG TARGETARCH
ARG ENABLE_COVERAGE=false

WORKDIR /workspace/may/
COPY may/api api
COPY may/go.mod may/go.sum ./

WORKDIR /workspace/drivers/ibm/
# Copy the Go Modules manifests
COPY drivers/ibm/go.mod drivers/ibm/go.sum ./
# cache deps before building and copying source so that we don't need to re-download as much
# and so that source changes don't invalidate our downloaded layer
RUN go mod download

# Copy the Go source (relies on .dockerignore to filter)
COPY drivers/ibm/ .

## Copy dependencies
WORKDIR /workspace
COPY may/pkg/driver/ may/pkg/driver/

# Build with or without coverage instrumentation
WORKDIR /workspace/drivers/ibm/
RUN if [ "$ENABLE_COVERAGE" = "true" ]; then \
        echo "Building with coverage instrumentation..."; \
        CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH} go build -cover -covermode=atomic -tags=coverage -o /tmp/manager ./cmd; \
    else \
        echo "Building production binary..."; \
        CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH} go build -a -o /tmp/manager cmd/main.go; \
    fi

FROM registry.access.redhat.com/ubi10/ubi-micro@sha256:1521ee33ad17174d49e378027232eaf0ca114288e4db3a1d9e6a1a73febfd805
WORKDIR /
COPY --from=builder /tmp/manager .
USER 65532:65532

ENTRYPOINT ["/manager"]
