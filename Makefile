BINARY_NAME=csible2mqtt
VERSION=$(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS=-ldflags "-X csible2mqtt/pkg/version.Version=$(VERSION)"

# Run golangci-lint through mise so the version pinned in .config/mise.toml is
# used (matching CI). Fall back to whatever is on PATH if mise is unavailable.
MISE := $(shell command -v mise >/dev/null 2>&1 && echo mise)
GOLANGCI_LINT := $(if $(MISE),$(MISE) exec -- golangci-lint,golangci-lint)

.PHONY: help build build-all test test-coverage docker docker-test clean fmt lint lint-fix install-tools check-all setup-dev deps run version

.DEFAULT_GOAL := help

build: ## Build the application
	go build $(LDFLAGS) -o $(BINARY_NAME) ./cmd/csible2mqtt

build-all: ## Build for multiple platforms
	GOOS=linux GOARCH=amd64 go build $(LDFLAGS) -o $(BINARY_NAME)-linux-amd64 ./cmd/csible2mqtt
	GOOS=linux GOARCH=arm64 go build $(LDFLAGS) -o $(BINARY_NAME)-linux-arm64 ./cmd/csible2mqtt
	GOOS=darwin GOARCH=amd64 go build $(LDFLAGS) -o $(BINARY_NAME)-darwin-amd64 ./cmd/csible2mqtt
	GOOS=darwin GOARCH=arm64 go build $(LDFLAGS) -o $(BINARY_NAME)-darwin-arm64 ./cmd/csible2mqtt

test: ## Run tests
	go test -v ./...

test-coverage: ## Run tests with coverage
	go test -v -coverprofile=coverage.out ./...
	go tool cover -html=coverage.out -o coverage.html

docker: ## Build Docker image
	docker build --build-arg VERSION=$(VERSION) -t $(BINARY_NAME):$(VERSION) -f Containerfile .
	docker tag $(BINARY_NAME):$(VERSION) $(BINARY_NAME):latest

docker-test: ## Build and test with docker compose
	cd integration-tests && docker compose up --build

clean: ## Clean build artifacts
	go clean
	rm -f $(BINARY_NAME)*
	rm -f coverage.out coverage.html
	cd integration-tests && docker compose down -v

fmt: ## Format code
	$(GOLANGCI_LINT) fmt

lint: ## Lint code with strict rules
	$(GOLANGCI_LINT) run

lint-fix: ## Lint code and auto-fix issues
	$(GOLANGCI_LINT) run --fix

install-tools: ## Install development tools (pinned by .config/mise.toml)
	mise install

check-all: fmt lint test ## Run all quality checks

setup-dev: install-tools deps ## Setup development environment
	@echo "Development environment setup complete!"
	@echo ""
	@echo "Available commands:"
	@$(MAKE) help

deps: ## Update dependencies
	go mod tidy
	go mod download

run: ## Run the application with sample config
	go run ./cmd/csible2mqtt -config integration-tests/sample-config.yaml

version: ## Show version
	@echo $(VERSION)

help: ## Show help
	@echo ''
	@echo 'Usage:'
	@echo '  make <target>'
	@echo ''
	@echo 'Targets:'
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z_-]+:.*## / { printf "  %-15s %s\n", $$1, $$2 }' $(MAKEFILE_LIST)
