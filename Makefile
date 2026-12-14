.PHONY: help build test lint fmt vet staticcheck vuln-check docker-build docker-test integration-test replay clean

# Default target
help:
	@echo "Grovix Execution Engine - Development Commands"
	@echo ""
	@echo "Build:"
	@echo "  build           Build the executor binary"
	@echo "  docker-build    Build the runner Docker image"
	@echo ""
	@echo "Test:"
	@echo "  test            Run unit tests"
	@echo "  integration-test Run integration tests (requires Docker)"
	@echo "  replay          Run replay self-test"
	@echo ""
	@echo "Code Quality:"
	@echo "  fmt             Format code with gofmt"
	@echo "  vet             Run go vet"
	@echo "  staticcheck     Run staticcheck"
	@echo "  vuln-check      Run govulncheck"
	@echo "  lint            Run all linters (fmt, vet, staticcheck)"
	@echo ""
	@echo "Development:"
	@echo "  run             Run the executor locally"
	@echo "  clean           Clean build artifacts"

# Build the executor binary
build:
	go build -o bin/executor ./cmd/executor

# Build the runner Docker image
docker-build:
	docker build -t grovix-runner:local .

# Run unit tests
test:
	go test -race ./...

# Run integration tests (requires docker-build first)
integration-test:
	@if [ -z "$(TEST_SANDBOX_IMAGE)" ]; then \
		echo "Set TEST_SANDBOX_IMAGE=grovix-runner:local"; \
		exit 1; \
	fi
	go test -count=1 -timeout 5m ./integration/...

# Run replay self-test
replay:
	@if [ -z "$(EXECUTION_SERVICE_API_KEY)" ]; then \
		echo "Set EXECUTION_SERVICE_API_KEY"; \
		exit 1; \
	fi
	go run ./cmd/replay -url http://localhost:3000 -repeat 5 -concurrency 10

# Run the executor locally
run:
	@if [ -z "$(EXECUTION_SERVICE_API_KEY)" ]; then \
		echo "Set EXECUTION_SERVICE_API_KEY"; \
		exit 1; \
	fi
	go run ./cmd/executor

# Format code
fmt:
	gofmt -w .

# Run go vet
vet:
	go vet ./...

# Run staticcheck
staticcheck:
	staticcheck ./...

# Run govulncheck
vuln-check:
	govulncheck ./...

# Run all linters
lint: fmt vet staticcheck vuln-check

# Clean build artifacts
clean:
	rm -rf bin/
	docker rmi grovix-runner:local 2>/dev/null || true

# Full CI pipeline locally
ci: lint test docker-build integration-test replay
	@echo "All checks passed!"