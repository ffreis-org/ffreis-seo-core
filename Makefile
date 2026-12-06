SHELL := /bin/bash

.DEFAULT_GOAL := ci

GOFMT ?= gofmt
GOLANGCI_LINT ?= golangci-lint
GITLEAKS ?= gitleaks
GOVULNCHECK ?= govulncheck

# Whole-module (./...) coverage floor — the fleet value, not this repo's current
# number (measured 89.9% at the time of writing, so there is ~15pt of headroom).
#
# Declared here AND defaulted to the same 75 inside
# scripts/hooks/check_coverage_gate.sh, and exported to the script by the
# coverage-gate targets below, so the local hook, `make coverage-gate` and the
# CI `coverage-threshold: 75` input in .github/workflows/coverage.yml all
# enforce one number. Overriding COVERAGE_MIN on the command line moves the
# local gate only; the CI input is deliberately separate so a local override
# cannot lower the gate that actually guards main.
COVERAGE_MIN ?= 75

LEFTHOOK_VERSION ?= 1.7.10
LEFTHOOK_DIR ?= $(CURDIR)/.bin
LEFTHOOK_BIN ?= $(LEFTHOOK_DIR)/lefthook

# All library code lives under ./pkg/... — this repo has no internal/, which is
# what the fleet templates default these to.
MUTATION_PACKAGES ?= ./pkg/...
MUTATION_THRESHOLD ?= 60
FUZZ_PACKAGES ?= ./pkg/...
FUZZ_TIME ?= 30s

.PHONY: ci help fmt fmt-check vet lint validate build build-all install test cover \
	test-race coverage-gate integration-coverage-gate quality-gates \
	mutation fuzz hook-generated-drift secrets-scan-staged \
	lefthook-bootstrap lefthook-install lefthook-run lefthook setup \
	ci-list install-act ci-local

help: ## Show available targets
	@awk 'BEGIN {FS = ":.*## "; printf "Targets:\n"} /^[a-zA-Z0-9_.-]+:.*## / {printf "  %-26s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

# ── Format, lint, build ──────────────────────────────────────────────────────

fmt: ## Format all Go files in place
	$(GOFMT) -w ./cmd ./pkg

fmt-check: ## Fail if Go files are not gofmt-formatted
	@out="$$(gofmt -l ./cmd ./pkg)"; \
	if [ -n "$$out" ]; then echo "unformatted:"; echo "$$out"; exit 1; fi

vet: ## go vet
	go vet ./...

lint: ## Run golangci-lint
	@./scripts/hooks/check_required_tools.sh $(GOLANGCI_LINT)
	$(GOLANGCI_LINT) run

validate: ## Static analysis and compilation check (go vet + build)
	go vet ./...
	go build -o /dev/null ./...

build: ## Build all packages
	go build ./...

build-all: ## Compile all packages — required by the lefthook release tier's cross-build
	go build -o /dev/null ./...

install: ## Install the seo CLI from this checkout to $GOBIN (or GOPATH/bin)
	go install ./cmd/seo

# ── Test and coverage ────────────────────────────────────────────────────────

test: ## Run unit tests
	go test -race -shuffle=on ./...

test-race: ## Run tests with race detector
	go test -race -shuffle=on ./...

cover: ## Per-package coverage summary (no gate)
	go test -cover ./...

coverage-gate: ## Run tests with coverage and fail if below COVERAGE_MIN
	@COVERAGE_MIN="$(COVERAGE_MIN)" ./scripts/hooks/check_coverage_gate.sh

integration-coverage-gate: ## Run //go:build integration tests with coverage and fail if below COVERAGE_MIN (no-op if no integration-tagged files exist)
	@COVERAGE_MIN="$(COVERAGE_MIN)" ./scripts/hooks/check_integration_coverage_gate.sh

quality-gates: ## Run strict pre-push quality gates (test + race + coverage + govulncheck)
	@./scripts/hooks/check_required_tools.sh $(GOVULNCHECK)
	$(MAKE) test
	$(MAKE) test-race
	$(MAKE) coverage-gate
	$(GOVULNCHECK) ./...

## mutation: run mutation testing with gremlins (slow — CI only)
mutation:
	@which gremlins >/dev/null 2>&1 || go install github.com/go-gremlins/gremlins/cmd/gremlins@latest
	gremlins unleash --threshold-efficacy $(MUTATION_THRESHOLD) $(MUTATION_PACKAGES)

## fuzz: run all Fuzz* targets for FUZZ_TIME each (default 30s — quick CI smoke-test)
fuzz:
	@for pkg in $$(go list $(FUZZ_PACKAGES)); do \
		targets=$$(go test -list 'Fuzz.*' "$$pkg" 2>/dev/null | grep '^Fuzz' || true); \
		for target in $$targets; do \
			echo "→ $$pkg/$$target ($(FUZZ_TIME))"; \
			go test -run='^$$' -fuzz="^$${target}$$" -fuzztime="$(FUZZ_TIME)" "$$pkg"; \
		done; \
	done

# ── Hooks ────────────────────────────────────────────────────────────────────

hook-generated-drift: ## Run generate target if present and fail on drift
	@set -euo pipefail; \
	if $(MAKE) -n generate >/dev/null 2>&1; then \
		$(MAKE) generate; \
		if ! git diff --quiet -- .; then \
			echo "Generated files are out of date. Run 'make generate' and commit updates."; \
			git status --short; \
			exit 1; \
		fi; \
	else \
		echo "No 'generate' target found; skipping generated drift check."; \
	fi

secrets-scan-staged: ## Scan staged diff for secrets
	@./scripts/hooks/check_required_tools.sh $(GITLEAKS)
	$(GITLEAKS) protect --staged --redact

lefthook-bootstrap: ## Download lefthook binary into ./.bin
	LEFTHOOK_VERSION="$(LEFTHOOK_VERSION)" BIN_DIR="$(LEFTHOOK_DIR)" bash ./scripts/bootstrap_lefthook.sh

lefthook-install: lefthook-bootstrap ## Install git hooks if missing
	@if [ -x "$(LEFTHOOK_BIN)" ] && [ -x ".git/hooks/pre-commit" ] && [ -x ".git/hooks/pre-push" ] && [ -x ".git/hooks/commit-msg" ]; then \
		echo "lefthook hooks already installed"; \
		exit 0; \
	fi
	LEFTHOOK="$(LEFTHOOK_BIN)" "$(LEFTHOOK_BIN)" install

lefthook-run: lefthook-bootstrap ## Run hooks (pre-commit + commit-msg + pre-push)
	LEFTHOOK="$(LEFTHOOK_BIN)" "$(LEFTHOOK_BIN)" run pre-commit
	@tmp_msg="$$(mktemp)"; \
	echo "chore(hooks): validate commit-msg hook" > "$$tmp_msg"; \
	LEFTHOOK="$(LEFTHOOK_BIN)" "$(LEFTHOOK_BIN)" run commit-msg -- "$$tmp_msg"; \
	rm -f "$$tmp_msg"
	LEFTHOOK="$(LEFTHOOK_BIN)" "$(LEFTHOOK_BIN)" run pre-push

lefthook: lefthook-bootstrap lefthook-install lefthook-run ## Install hooks and run them

setup: lefthook ## Install hooks and verify dev tools
	@./scripts/hooks/check_required_tools.sh $(GOLANGCI_LINT) $(GITLEAKS) $(GOVULNCHECK) || true

# ── CI ───────────────────────────────────────────────────────────────────────

# No validate-metrics target: the only number this repo published was the score,
# and the score moved to the private advisor with its metric registry. Nothing
# here publishes a metric, so there is nothing for a registry to declare.
ci: fmt-check vet build test cover ## Standard CI gate

ci-list: ## List local CI workflows
	@ls -1 .github/workflows | sort

# ── Local CI (act-based fallback when GH Actions quota is hit) ───────────────
# v1.2.1
PLATFORM_STANDARDS_SHA ?= 3c787edb4e96ddea2e86b2add2c32139685e8db7
PLATFORM_STANDARDS_RAW ?= https://raw.githubusercontent.com/FelipeFuhr/ffreis-platform-standards

install-act: ## Download pinned act binary into .bin/
	@mkdir -p scripts
	@curl -fsSL "$(PLATFORM_STANDARDS_RAW)/$(PLATFORM_STANDARDS_SHA)/scripts/install_act.sh" \
		-o scripts/install_act.sh && chmod +x scripts/install_act.sh
	@bash ./scripts/install_act.sh

ci-local: ## Run workflows locally via act (GH Actions quota fallback). Args via ARGS=...
	@mkdir -p scripts
	@curl -fsSL "https://raw.githubusercontent.com/FelipeFuhr/ffreis-platform-ci-local/v1.0.0/scripts/run-ci-local.sh" \
		-o scripts/run-ci-local.sh && chmod +x scripts/run-ci-local.sh
	@CI_LOCAL_FINDINGS_REF=v1.0.0 PATH="$(CURDIR)/.bin:$(PATH)" bash ./scripts/run-ci-local.sh $(ARGS)
