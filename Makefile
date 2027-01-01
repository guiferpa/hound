# Entry point for every development job. Run `make` to list targets.

GO    ?= go
PKGS  ?= ./...
BENCH ?= .

# Tools live in a project-local directory with the version in the file name.
# Each tool is a file target, so make installs it only when that exact version
# is missing: re-running is a no-op, and bumping the version installs the new
# one. Nothing depends on PATH, GOBIN, asdf or Homebrew.
BIN_DIR := $(CURDIR)/.bin

GOLANGCI_LINT_VERSION := v2.14.0
# Commit of the v2.14.0 tag, pinned so the installer script cannot change under
# us. The script verifies the checksum of the release it downloads.
GOLANGCI_LINT_COMMIT := 114493f9b3e7257d29e4130f2b4a4aadefbb6845
LINTER := $(BIN_DIR)/golangci-lint-$(GOLANGCI_LINT_VERSION)

# Flashcards: one TSV per phase (id, front, back, tags), header row first.
CARDS     := $(sort $(wildcard docs/cards/*.tsv))
ANKI_FILE := dist/hound-anki.txt

.DEFAULT_GOAL := help

.PHONY: help
help: ## List available targets
	@grep -E '^[a-zA-Z_-]+:.*## ' $(MAKEFILE_LIST) | \
		awk 'BEGIN {FS = ":.*## "} {printf "  %-12s %s\n", $$1, $$2}'

.PHONY: check
check: lint cards-check build test ## Run the gate every commit must pass

.PHONY: lint
lint: $(LINTER) ## Run linters and formatting checks
	$(LINTER) run $(PKGS)

.PHONY: fmt
fmt: $(LINTER) ## Format all Go files in place
	$(LINTER) fmt

.PHONY: build
build: ## Compile every package
	$(GO) build $(PKGS)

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

.PHONY: cards
cards: cards-check ## Build the Anki import file from docs/cards
	@mkdir -p $(dir $(ANKI_FILE))
	@{ printf '#separator:tab\n#html:true\n#notetype:Basic\n#deck:Hound\n#guid column:1\n#tags column:4\n'; \
		for f in $(CARDS); do tail -n +2 "$$f"; done; } > $(ANKI_FILE)
	@echo "wrote $(ANKI_FILE): $$(grep -vc '^#' $(ANKI_FILE)) cards; import it in Anki with File > Import"

.PHONY: cards-check
cards-check: ## Validate flashcard files: header, 4 fields per row, unique ids
	@[ -z "$(CARDS)" ] || awk -F'\t' ' \
		FNR == 1 { if ($$0 != "id\tfront\tback\ttags") { print FILENAME ": bad header"; bad = 1 }; next } \
		NF != 4 { print FILENAME ":" FNR ": " NF " fields, want 4"; bad = 1 } \
		$$1 !~ /^hound-[0-9][0-9]-[0-9][0-9][0-9]$$/ { print FILENAME ":" FNR ": bad id " $$1; bad = 1 } \
		seen[$$1]++ { print FILENAME ":" FNR ": duplicate id " $$1; bad = 1 } \
		END { exit bad }' $(CARDS)

.PHONY: clean
clean: ## Remove build, coverage and flashcard artifacts
	rm -rf bin dist coverage.out

.PHONY: clean-tools
clean-tools: ## Remove project-local tools; they reinstall on demand
	rm -rf $(BIN_DIR)

$(LINTER):
	@echo "==> Installing golangci-lint $(GOLANGCI_LINT_VERSION)..."
	@mkdir -p $(BIN_DIR)
	@curl -sSfL https://raw.githubusercontent.com/golangci/golangci-lint/$(GOLANGCI_LINT_COMMIT)/install.sh | \
		sh -s -- -b $(BIN_DIR) $(GOLANGCI_LINT_VERSION)
	@mv $(BIN_DIR)/golangci-lint $@
