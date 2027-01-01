# Entry point for every development job. Run `make` to list targets.

GO    ?= go
PKGS  ?= ./...
BENCH ?= .

.DEFAULT_GOAL := help

.PHONY: help
help: ## List available targets
	@grep -E '^[a-zA-Z_-]+:.*## ' $(MAKEFILE_LIST) | \
		awk 'BEGIN {FS = ":.*## "} {printf "  %-10s %s\n", $$1, $$2}'

.PHONY: check
check: fmt-check build vet test ## Run the gate every commit must pass

.PHONY: fmt
fmt: ## Format all Go files in place
	gofmt -w .

.PHONY: fmt-check
fmt-check: ## Fail if any Go file needs formatting
	@files="$$(gofmt -l .)"; \
	if [ -n "$$files" ]; then echo "needs gofmt:"; echo "$$files"; exit 1; fi

.PHONY: build
build: ## Compile every package
	$(GO) build $(PKGS)

.PHONY: vet
vet: ## Run go vet
	$(GO) vet $(PKGS)

.PHONY: test
test: ## Run tests with the race detector
	$(GO) test -race $(PKGS)

.PHONY: bench
bench: ## Run benchmarks; narrow with BENCH=<regex> PKGS=<pattern>
	$(GO) test -run='^$$' -bench='$(BENCH)' -benchmem $(PKGS)

.PHONY: cover
cover: ## Report test coverage per function
	$(GO) test -coverprofile=coverage.out $(PKGS)
	$(GO) tool cover -func=coverage.out

.PHONY: clean
clean: ## Remove build and coverage artifacts
	rm -rf bin coverage.out
