IMG ?= ghcr.io/taanvi/finops-controller:latest
# Target arch is the Oracle Ampere VM: arm64.
PLATFORM ?= linux/arm64

.PHONY: all
all: fmt vet test build

.PHONY: fmt
fmt:
	go fmt ./...

.PHONY: vet
vet:
	go vet ./...

.PHONY: test
test:
	go test ./... -count=1

.PHONY: build
build:
	go build -o bin/finops-controller ./cmd

# Cross-compile for the Ampere VM without Docker.
.PHONY: build-arm64
build-arm64:
	GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -o bin/finops-controller-arm64 ./cmd

# Run locally against your kubeconfig. Defaults assume `scripts/20-dev-portforward.sh`
# is running (Prometheus on :9090, OpenCost on :9003).
.PHONY: run
run:
	go run ./cmd --zap-devel

# Build + push a single-arch arm64 image (matches the VM). Needs buildx.
.PHONY: docker-build
docker-build:
	docker buildx build --platform $(PLATFORM) -t $(IMG) --load .

.PHONY: docker-push
docker-push:
	docker buildx build --platform $(PLATFORM) -t $(IMG) --push .
