# APEX Agent — common tasks. Run `make help`.
SHELL := /bin/bash
ROOT := $(shell pwd)
BIN := $(ROOT)/bin

.PHONY: help setup build apexd browser-deps dashboard dev test test-go test-python test-browser test-live bench typecheck install-service uninstall-service check clean

help:
	@grep -E '^[a-z-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN{FS=":.*?## "}{printf "  %-18s %s\n",$$1,$$2}'

setup: ## One-time setup for Apple Silicon macOS (deps, browser, build)
	./scripts/setup-macos.sh

build: apexd dashboard ## Build Go service and dashboard

apexd: ## Build the Go service binary into bin/
	@mkdir -p $(BIN) && go build -trimpath -o $(BIN)/apexd ./cmd/apexd

browser-deps: ## Install browser-service dependencies
	cd browser-service && npm ci --no-audit --no-fund

dashboard: ## Build the React dashboard into dashboard/dist
	cd dashboard && (test -d node_modules || npm ci --no-audit --no-fund) && npm run build

dev: ## One-command development startup (browser service + API + dashboard)
	./scripts/dev.sh

test: test-go test-python test-browser ## All automated tests (mocked providers, real sandbox, real browser)

test-go: ## Go unit + end-to-end tests (race detector)
	go test -race ./...

test-python: ## Python sandbox/validation tests
	python3 -m unittest discover -s python/tests -v

test-browser: ## Playwright tests against the local lab
	cd browser-service && npm test

test-live: ## Live smoke tests (only providers with configured keys / running Ollama)
	./scripts/smoke-live.sh

bench: ## Browser performance benchmark → docs/BENCHMARKS.md
	cd browser-service && npm run bench

typecheck: ## TypeScript typecheck (browser service + dashboard)
	cd browser-service && npx tsc --noEmit && cd ../dashboard && npx tsc --noEmit

check: apexd ## Print loaded configuration (no secrets)
	$(BIN)/apexd -check

install-service: build ## Install launchd agents (auto-start at login)
	./scripts/install-launchd.sh

uninstall-service: ## Remove launchd agents
	./scripts/uninstall-launchd.sh

clean:
	rm -rf $(BIN) dashboard/dist browser-service/artifacts
