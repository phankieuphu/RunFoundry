BINARY  := runfoundry
PKG     := ./cmd/server
BIN_DIR := bin

PORT      ?= 7340
PROVIDER  ?= claude
TIMEOUT   ?= 2m
ARGS      ?=

DB_NAME      ?= runfoundry
DATABASE_URL ?= postgres://localhost:5432/$(DB_NAME)?sslmode=disable
export DATABASE_URL

.DEFAULT_GOAL := help

.PHONY: help db-create db-drop db-psql run run-live run-live-readonly run-dev check-providers prompt web-install web-dev web-build web-check build test test-race cover fmt vet tidy check clean

help: ## Show available targets
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-16s\033[0m %s\n", $$1, $$2}'

## --- Database ---

db-create: ## Create the local Postgres database (no-op if it exists)
	@psql -d postgres -Atc "SELECT 1 FROM pg_database WHERE datname = '$(DB_NAME)'" | grep -q 1 || createdb $(DB_NAME)

db-drop: ## Drop the local Postgres database and all run history
	dropdb --if-exists $(DB_NAME)

db-psql: ## Open psql on the run database
	psql "$(DATABASE_URL)"

## --- Run ---

run: ## Run the web app with the bundled demo provider
	go run $(PKG) start --foreground -live=false -port $(PORT) $(ARGS)

run-live: ## Run with signed-in provider CLIs that can edit files and run any command (full access)
	go run $(PKG) start --foreground -live -full-access -port $(PORT) $(ARGS)

run-live-readonly: ## Run with signed-in provider CLIs limited to reading files (sandboxed)
	go run $(PKG) start --foreground -live --no-full-access -port $(PORT) $(ARGS)

run-dev: ## Run the web app loading workflows from ./workflows on disk
	go run $(PKG) start --foreground -live=false -workflows ./workflows -port $(PORT) $(ARGS)

check-providers: ## Report installed provider CLI versions and login status
	go run $(PKG) -check-providers

prompt: ## Send stdin to one provider: make prompt PROVIDER=codex < prompt.txt
	go run $(PKG) -provider $(PROVIDER) -timeout $(TIMEOUT)

## --- Web UI ---

web/node_modules: web/package.json web/package-lock.json
	cd web && npm ci
	@touch $@

web-install: web/node_modules ## Install web UI dependencies (npm ci)

web-dev: web/node_modules ## Vite dev server with hot reload on :5173, proxying /api to :$(PORT)
	cd web && API_URL=http://127.0.0.1:$(PORT) npm run dev

web-build: web/node_modules ## Type-check and build the web UI into web/dist
	cd web && npm run build

web-check: web/node_modules ## Type-check the web UI
	cd web && npm run typecheck

## --- Build ---

build: web-build ## Build the UI, then the standalone binary with the UI inside, into ./bin
	CGO_ENABLED=0 go build -o $(BIN_DIR)/$(BINARY) $(PKG)

## --- Quality ---

test: ## Run all tests
	go test ./...

test-race: ## Run all tests with the race detector
	go test -race ./...

cover: ## Run tests and open an HTML coverage report
	@mkdir -p $(BIN_DIR)
	go test -coverprofile=$(BIN_DIR)/coverage.out ./...
	go tool cover -html=$(BIN_DIR)/coverage.out

fmt: ## Format Go code
	gofmt -s -w .

vet: ## Run go vet
	go vet ./...

tidy: ## Tidy go.mod and go.sum
	go mod tidy

check: vet test ## Run vet and tests (pre-commit check)
	@test -z "$$(gofmt -l .)" || (echo "Unformatted files:"; gofmt -l .; exit 1)

clean: ## Remove build artifacts
	rm -rf $(BIN_DIR)
	find web/dist -mindepth 1 ! -name .gitkeep -delete
