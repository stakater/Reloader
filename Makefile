# note: call scripts from /scripts

.PHONY: default build build-image test stop push apply deploy release release-all manifest push vulncheck scan-image scan-chart

OS ?= linux
ARCH ?= ???
ALL_ARCH ?= arm64 arm amd64

BUILDER_IMAGE ?=
BASE_IMAGE    ?=
BINARY ?= Reloader
DOCKER_IMAGE ?= ghcr.io/stakater/reloader

# Default value "dev"
VERSION ?= 0.0.1

# Full image reference (used for docker-build)
IMG ?= $(DOCKER_IMAGE):v$(VERSION)

REPOSITORY_GENERIC = ${DOCKER_IMAGE}:${VERSION}
REPOSITORY_ARCH = ${DOCKER_IMAGE}:v${VERSION}-${ARCH}
BUILD=

GOCMD = go
GOFLAGS ?= $(GOFLAGS:)
GOPROXY   ?=
GOPRIVATE ?=

# Version information for ldflags
GIT_COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo "unknown")
BUILD_DATE ?= $(shell date -u +"%Y-%m-%dT%H:%M:%SZ")
EDITION ?= oss
LDFLAGS = -s -w \
	-X github.com/stakater/Reloader/pkg/metadata.Version=$(VERSION) \
	-X github.com/stakater/Reloader/pkg/metadata.Commit=$(GIT_COMMIT) \
	-X github.com/stakater/Reloader/pkg/metadata.BuildDate=$(BUILD_DATE) \
	-X github.com/stakater/Reloader/pkg/metadata.Edition=$(EDITION)

## Location to install dependencies to
LOCALBIN ?= $(shell pwd)/bin
$(LOCALBIN):
	mkdir -p $(LOCALBIN)

## Tool Binaries
KUBECTL ?= kubectl
KUSTOMIZE ?= $(LOCALBIN)/kustomize-$(KUSTOMIZE_VERSION)
CONTROLLER_GEN ?= $(LOCALBIN)/controller-gen-$(CONTROLLER_TOOLS_VERSION)
ENVTEST ?= $(LOCALBIN)/setup-envtest-$(ENVTEST_VERSION)
YQ ?= $(LOCALBIN)/yq

## Tool Versions
KUSTOMIZE_VERSION ?= v5.3.0
CONTROLLER_TOOLS_VERSION ?= v0.14.0
ENVTEST_VERSION ?= release-0.17

YQ_VERSION ?= v4.27.5
YQ_DOWNLOAD_URL = "https://github.com/mikefarah/yq/releases/download/$(YQ_VERSION)/yq_$(OS)_$(ARCH)"

.PHONY: yq
yq: $(YQ) ## Download YQ locally if needed
$(YQ):
	@test -d $(LOCALBIN) || mkdir -p $(LOCALBIN)
	@curl --retry 3 -fsSL $(YQ_DOWNLOAD_URL) -o $(YQ) || { \
		echo "Failed to download yq from $(YQ_DOWNLOAD_URL). Please check the URL and your network connection."; \
		exit 1; \
	}
	@chmod +x $(YQ)
	@echo "yq downloaded successfully to $(YQ)."

.PHONY: kustomize
kustomize: $(KUSTOMIZE) ## Download kustomize locally if necessary.
$(KUSTOMIZE): $(LOCALBIN)
	$(call go-install-tool,$(KUSTOMIZE),sigs.k8s.io/kustomize/kustomize/v5,$(KUSTOMIZE_VERSION))

.PHONY: controller-gen
controller-gen: $(CONTROLLER_GEN) ## Download controller-gen locally if necessary.
$(CONTROLLER_GEN): $(LOCALBIN)
	$(call go-install-tool,$(CONTROLLER_GEN),sigs.k8s.io/controller-tools/cmd/controller-gen,$(CONTROLLER_TOOLS_VERSION))

.PHONY: envtest
envtest: $(ENVTEST) ## Download setup-envtest locally if necessary.
$(ENVTEST): $(LOCALBIN)
	$(call go-install-tool,$(ENVTEST),sigs.k8s.io/controller-runtime/tools/setup-envtest,$(ENVTEST_VERSION))


# go-install-tool will 'go install' any package with custom target and name of binary, if it doesn't exist
# $1 - target path with name of binary (ideally with version)
# $2 - package url which can be installed
# $3 - specific version of package
define go-install-tool
@[ -f $(1) ] || { \
set -e; \
package=$(2)@$(3) ;\
echo "Downloading $${package}" ;\
GOBIN=$(LOCALBIN) go install $${package} ;\
mv "$$(echo "$(1)" | sed "s/-$(3)$$//")" $(1) ;\
}
endef

default: build test

install:
	"$(GOCMD)" mod download

run:
	go run ./cmd/reloader

build:
	"$(GOCMD)" build ${GOFLAGS} -ldflags '${LDFLAGS}' -o "${BINARY}" ./cmd/reloader

GOVULNCHECK_VERSION ?= v1.10.0
CHART_DIR ?= deployments/kubernetes/chart/reloader

vulncheck: ## Fail on known vulnerabilities reachable from Reloader's code (govulncheck)
	go run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) ./...

scan-image: ## Fail on fixable HIGH/CRITICAL vulnerabilities in IMG (trivy)
	trivy image --exit-code 1 --ignore-unfixed --severity HIGH,CRITICAL --scanners vuln --ignorefile .trivyignore $(IMG)

# Renders the chart first: trivy skips a chart whose dependencies are not vendored and still exits 0.
# Two renders: cluster-wide (the default) and namespaced, the only mode that renders the Roles.
scan-chart: ## Fail on HIGH/CRITICAL misconfigurations in the rendered Helm chart (trivy)
	@tmp=$$(mktemp -d) && cp -R $(CHART_DIR) $$tmp/chart && mkdir $$tmp/out && \
	helm dependency build $$tmp/chart >/dev/null && \
	helm template reloader $$tmp/chart > $$tmp/out/cluster.yaml && test -s $$tmp/out/cluster.yaml && \
	helm template reloader $$tmp/chart --set reloader.watchGlobally=false --set 'reloader.namespaces={team-a}' \
		> $$tmp/out/namespaced.yaml && grep -q '^kind: Role$$' $$tmp/out/namespaced.yaml && \
	trivy config --exit-code 1 --severity HIGH,CRITICAL --ignorefile .trivyignore $$tmp/out

lint: ## Run golangci-lint on the codebase
	go tool golangci-lint run ./...

fmt: ## Format all Go files
	go tool goimports -w -local github.com/stakater/Reloader .
	gofmt -w .

build-image:
	docker buildx build \
		--platform ${OS}/${ARCH} \
		--build-arg GOARCH=$(ARCH) \
		--build-arg BUILDER_IMAGE=$(BUILDER_IMAGE) \
		--build-arg BASE_IMAGE=${BASE_IMAGE} \
		--build-arg GOPROXY=${GOPROXY} \
		--build-arg GOPRIVATE=${GOPRIVATE} \
		-t "${REPOSITORY_ARCH}" \
		--load \
		-f Dockerfile \
		.

push:
	docker push ${REPOSITORY_ARCH}

release: build-image push manifest

release-all:
	-rm -rf ~/.docker/manifests/*
	# Make arch-specific release
	@for arch in $(ALL_ARCH) ; do \
		echo Make release: $$arch ; \
		make release ARCH=$$arch ; \
	done

	set -e
	docker manifest push --purge $(REPOSITORY_GENERIC)

manifest:
	set -e
	docker manifest create -a $(REPOSITORY_GENERIC) $(REPOSITORY_ARCH)
	docker manifest annotate --arch $(ARCH) $(REPOSITORY_GENERIC)  $(REPOSITORY_ARCH)

test:
	"$(GOCMD)" test -timeout 1800s -v -count=1 ./internal/... ./test/e2e/utils/...

##@ E2E Tests

E2E_IMG ?= ghcr.io/stakater/reloader:test
E2E_TIMEOUT ?= 45m
KIND_CLUSTER ?= reloader-e2e
CONTAINER_RUNTIME ?= $(shell command -v docker 2>/dev/null || command -v podman 2>/dev/null)
# Set SKIP_BUILD=true to skip the image build/load steps and use a pre-built image.
SKIP_BUILD ?= false
# Number of parallel Ginkgo workers. Defaults to 1 (sequential). Override with GINKGO_PROCS=N.
GINKGO_PROCS ?= 1

.PHONY: e2e-setup
e2e-setup: ## One-time setup: create Kind cluster and install dependencies (Argo, CSI, Vault)
	@if kind get clusters 2>/dev/null | grep -q "^$(KIND_CLUSTER)$$"; then \
		echo "Kind cluster $(KIND_CLUSTER) already exists"; \
	else \
		echo "Creating Kind cluster $(KIND_CLUSTER)..."; \
		kind create cluster --name $(KIND_CLUSTER); \
	fi
	./scripts/e2e-cluster-setup.sh

.PHONY: e2e
e2e: ## Run e2e tests (build/load image unless SKIP_BUILD=true, then run tests in parallel)
ifneq ($(SKIP_BUILD),true)
	$(CONTAINER_RUNTIME) build -t $(E2E_IMG) -f Dockerfile .
ifeq ($(notdir $(CONTAINER_RUNTIME)),podman)
	$(CONTAINER_RUNTIME) save $(E2E_IMG) -o /tmp/reloader-e2e.tar
	kind load image-archive /tmp/reloader-e2e.tar --name $(KIND_CLUSTER)
	rm -f /tmp/reloader-e2e.tar
else
	kind load docker-image $(E2E_IMG) --name $(KIND_CLUSTER)
endif
endif
	RELOADER_IMAGE=$(E2E_IMG) "$(GOCMD)" tool ginkgo --keep-going -v --procs=$(GINKGO_PROCS) --timeout=$(E2E_TIMEOUT) ./test/e2e/...

.PHONY: e2e-cleanup
e2e-cleanup: ## Cleanup: remove test resources and delete Kind cluster
	./scripts/e2e-cluster-cleanup.sh
	kind delete cluster --name $(KIND_CLUSTER)

.PHONY: e2e-ci
e2e-ci: e2e-setup e2e e2e-cleanup ## CI pipeline: setup, run tests, cleanup

##@ go-service contract (stakater/actions docs/pipelines.md): run by the standard CI, without secrets

CHART_DIR ?= deployments/kubernetes/chart/reloader
PLATFORMS ?= linux/amd64
IMAGE_DIR ?= _out/images
comma := ,
empty :=
space := $(empty) $(empty)
# UBI has no 32-bit arm base image.
UBI_PLATFORMS = $(subst $(space),$(comma),$(strip $(filter-out linux/arm linux/arm/v6 linux/arm/v7,$(subst $(comma),$(space),$(PLATFORMS)))))
IMAGE_BUILD_ARGS = --build-arg VERSION=$(VERSION) --build-arg COMMIT=$(GIT_COMMIT) --build-arg BUILD_DATE=$(BUILD_DATE) \
	--build-arg EDITION=$(EDITION) --build-arg GOPROXY=$(GOPROXY) --build-arg GOPRIVATE=$(GOPRIVATE)

.PHONY: verify helm-lint helm-test test-e2e docker-build
verify: ## Fail if Go files are not gofmt'd or go.mod/go.sum are not tidy
	test -z "$$(gofmt -l $$(git ls-files '*.go'))"
	"$(GOCMD)" mod tidy -diff

helm-lint: ## Lint the Helm chart
	helm lint $(CHART_DIR)

helm-test: ## Run the Helm chart's unit tests (helm-unittest plugin)
	helm unittest $(CHART_DIR)

test-e2e: ## E2E on a fresh Kind cluster (chart dependencies, setup, tests, cleanup)
	# The e2e suite installs the chart from source; its enterprise subchart must be present.
	helm dependency build $(CHART_DIR)
	$(MAKE) e2e-ci

docker-build: ## Build the distroless and UBI images for PLATFORMS as OCI archives in IMAGE_DIR (pushes nothing)
	mkdir -p $(IMAGE_DIR)/distroless-layout
	docker buildx build --platform $(PLATFORMS) $(IMAGE_BUILD_ARGS) -f Dockerfile \
		--output type=oci,dest=$(IMAGE_DIR)/distroless-layout,tar=false .
	tar -cf $(IMAGE_DIR)/distroless.tar -C $(IMAGE_DIR)/distroless-layout index.json oci-layout blobs
	# UBI takes /manager from the distroless image just built, not from a released one.
	docker buildx build --platform $(UBI_PLATFORMS) -f Dockerfile.ubi \
		--build-arg BUILDER_IMAGE=reloader-distroless \
		--build-context reloader-distroless=oci-layout://$(abspath $(IMAGE_DIR))/distroless-layout@$$(jq -r '.manifests[0].digest' $(IMAGE_DIR)/distroless-layout/index.json) \
		--output type=oci,dest=$(IMAGE_DIR)/ubi.tar .

stop:
	@docker stop "${BINARY}"

apply:
	kubectl apply -f deployments/manifests/ -n temp-reloader

deploy: binary-image push apply

.PHONY: k8s-manifests
k8s-manifests: ## Generate k8s manifests using Kustomize from 'manifests' folder
	go tool kustomize build ./deployments/kubernetes/ -o ./deployments/kubernetes/reloader.yaml

.PHONY: update-manifests-version
update-manifests-version: ## Generate k8s manifests using Kustomize from 'manifests' folder
	sed -i 's/image:.*/image: \"ghcr.io\/stakater\/reloader:v$(VERSION)"/g' deployments/kubernetes/manifests/deployment.yaml

YQ_VERSION = v4.42.1
YQ_BIN = $(shell pwd)/yq
CURRENT_ARCH := $(shell uname -m | sed 's/x86_64/amd64/' | sed 's/aarch64/arm64/')

YQ_DOWNLOAD_URL = "https://github.com/mikefarah/yq/releases/download/$(YQ_VERSION)/yq_linux_$(CURRENT_ARCH)"

yq-install:
	@echo "Downloading yq $(YQ_VERSION) for linux/$(CURRENT_ARCH)"
	@curl -sL $(YQ_DOWNLOAD_URL) -o $(YQ_BIN)
	@chmod +x $(YQ_BIN)
	@echo "yq $(YQ_VERSION) installed at $(YQ_BIN)"

# =============================================================================
# Load Testing
# =============================================================================

LOADTEST_BIN = test/loadtest/loadtest
LOADTEST_OLD_IMAGE ?= localhost/reloader:old
LOADTEST_NEW_IMAGE ?= localhost/reloader:new
LOADTEST_DURATION ?= 60
LOADTEST_SCENARIOS ?= all

.PHONY: loadtest-build loadtest-quick loadtest-full loadtest loadtest-clean

loadtest-build: ## Build loadtest binary
	cd test/loadtest && $(GOCMD) build -o loadtest ./cmd/loadtest

loadtest-quick: loadtest-build ## Run quick load tests (S1, S4, S6)
	cd test/loadtest && ./loadtest run \
		--old-image=$(LOADTEST_OLD_IMAGE) \
		--new-image=$(LOADTEST_NEW_IMAGE) \
		--scenario=S1,S4,S6 \
		--duration=$(LOADTEST_DURATION)

loadtest-full: loadtest-build ## Run full load test suite
	cd test/loadtest && ./loadtest run \
		--old-image=$(LOADTEST_OLD_IMAGE) \
		--new-image=$(LOADTEST_NEW_IMAGE) \
		--scenario=all \
		--duration=$(LOADTEST_DURATION)

loadtest: loadtest-build ## Run load tests with configurable scenarios (default: all)
	cd test/loadtest && ./loadtest run \
		--old-image=$(LOADTEST_OLD_IMAGE) \
		--new-image=$(LOADTEST_NEW_IMAGE) \
		--scenario=$(LOADTEST_SCENARIOS) \
		--duration=$(LOADTEST_DURATION)

loadtest-clean: ## Clean loadtest binary and results
	rm -f $(LOADTEST_BIN)
	rm -rf test/loadtest/results
