APP_NAME ?= bbox-exporter-ng
BUILD_DIR ?= bin
GO ?= go
DOCKER ?= docker
GO_VERSION ?= 1.27.5
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || printf dev)
IMAGE ?= $(APP_NAME):$(VERSION)

.DEFAULT_GOAL := help
.PHONY: help build binaries run test vet format generate clean docker-build compose-up compose-down

help: ## Show available targets
	@awk 'BEGIN {FS = ":.*##"} /^[a-zA-Z0-9_-]+:.*##/ { printf "  %-16s %s\n", $$1, $$2 }' $(MAKEFILE_LIST)

build: ## Build the exporter binary
	mkdir -p $(BUILD_DIR)
	$(GO) build -trimpath -ldflags "-X github.com/SR-G/sul.BuildVersion=$(VERSION)" -o $(BUILD_DIR)/$(APP_NAME) .

binaries: ## Build binaries for major operating systems and architectures
	mkdir -p $(BUILD_DIR)
	set -eu; \
	for platform in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64; do \
		GOOS=$${platform%/*}; \
		GOARCH=$${platform#*/}; \
		output="$(BUILD_DIR)/$(APP_NAME)-$$GOOS-$$GOARCH"; \
		if [ "$$GOOS" = windows ]; then output="$$output.exe"; fi; \
		echo "Building $$output"; \
		CGO_ENABLED=0 GOOS=$$GOOS GOARCH=$$GOARCH $(GO) build -trimpath -ldflags "-s -w -X github.com/SR-G/sul.BuildVersion=$(VERSION)" -o "$$output" .; \
	done

run: ## Run the exporter
	$(GO) run .

test: ## Run Go tests
	$(GO) test ./...

vet: ## Run go vet
	$(GO) vet ./...

format: ## Format Go source files
	find . -type f -name '*.go' -not -path './other_implementations/*' -not -path './vendor/*' -exec gofmt -w {} +

generate: ## Generate configuration documentation
	$(GO) generate ./...

clean: ## Remove generated binaries
	rm -rf $(BUILD_DIR)

docker-build: ## Build the container image
	$(DOCKER) build --build-arg GO_VERSION=$(GO_VERSION) --build-arg VERSION=$(VERSION) --tag $(IMAGE) .

docker-push-local: docker-build ## Push to private repo
	$(DOCKER) tag $(IMAGE) registry.tensin.org/bbox-exporter-ng
	$(DOCKER) push registry.tensin.org/bbox-exporter-ng

compose-up: ## Build and start the Compose service
	GO_VERSION=$(GO_VERSION) $(DOCKER) compose up --build --detach

compose-down: ## Stop the Compose service
	$(DOCKER) compose down
