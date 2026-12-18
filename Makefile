# DeepWrite developer commands. Requires Go 1.27+, Node 24+ and npm.
# Local demo without Docker: copy .env.example to .env, then run `make dev-api`
# and `make dev-web` in two terminals. Full stack: `make docker-up`.
GO ?= go
NPM ?= npm
COMPOSE ?= docker compose

.DEFAULT_GOAL := help

.PHONY: help setup dev-api dev-web test test-api test-api-pg test-web lint typecheck build-web migrate \
	docker-up docker-down docker-logs docker-config search-up db-up db-down db-reset smoke

help: ## Show available commands
	@awk 'BEGIN {FS = ":.*##"; printf "\nDeepWrite commands:\n\n"} /^[a-zA-Z0-9_-]+:.*##/ {printf "  \033[36m%-16s\033[0m %s\n", $$1, $$2} /^##/ {printf "\n%s\n", substr($$0,4)}' $(MAKEFILE_LIST)

## Local development
setup: ## Copy .env.example to .env if missing and install web dependencies
	@[ -f .env ] || cp .env.example .env
	@if [ -f apps/web/package-lock.json ]; then $(NPM) --prefix apps/web ci; else $(NPM) --prefix apps/web install; fi

dev-api: ## Run the Go API on :8080 (loads root .env)
	cd apps/api && $(GO) run ./cmd/api

dev-web: ## Run the Nuxt SPA on :3000 (proxies /api to :8080)
	$(NPM) --prefix apps/web run dev

## Quality
test: test-api test-web ## Run backend and frontend checks (Postgres integration tests need TEST_DATABASE_URL)
test-api: ## go test -race for the API (Postgres tests run when TEST_DATABASE_URL is set)
	cd apps/api && $(GO) test -race ./...
test-api-pg: ## Run all API tests incl. Postgres/pgvector (requires explicit TEST_DATABASE_URL; the suite TRUNCATEs app tables — use a disposable DB)
	@test -n "$TEST_DATABASE_URL" || (echo "Refusing to run: set TEST_DATABASE_URL to a DISPOSABLE database. The Postgres suite truncates app tables."; exit 1)
	cd apps/api && TEST_DATABASE_URL="$TEST_DATABASE_URL" $(GO) test -race -count=1 ./...
test-web: ## Typecheck + unit tests (if present) for the web app
	$(NPM) --prefix apps/web run typecheck
	$(NPM) --prefix apps/web run test --if-present
typecheck: ## Nuxt typecheck
	$(NPM) --prefix apps/web run typecheck
lint: ## gofmt + go vet
	@cd apps/api && test -z "$$(gofmt -l .)" || (echo "gofmt needed: run gofmt -w ." && exit 1)
	cd apps/api && $(GO) vet ./...
build-web: ## Build the static SPA into apps/web/.output/public
	$(NPM) --prefix apps/web run generate
migrate: ## Apply embedded migrations explicitly (STORE_MODE=postgres)
	cd apps/api && $(GO) run ./cmd/migrate

## Docker demo stack
docker-up: ## Build and start the full stack at http://localhost:3000
	$(COMPOSE) up --build -d
	@echo "DeepWrite: http://localhost:3000   Mailpit: http://localhost:8025"
docker-down: ## Stop the stack (volumes are kept)
	$(COMPOSE) down
docker-logs: ## Tail API and web logs
	$(COMPOSE) logs -f api web
docker-config: ## Validate docker-compose.yml
	$(COMPOSE) config -q
search-up: ## Start SearxNG (profile: search) at http://localhost:8888
	$(COMPOSE) --profile search up -d searxng

## Sandbox helpers (need the extracted .tools PostgreSQL, see docs/DEPLOYMENT.md)
db-up: ## Start the sandbox-local PostgreSQL+pgvector
	bash scripts/dev-db.sh start
db-down: ## Stop the sandbox-local PostgreSQL
	bash scripts/dev-db.sh stop
db-reset: ## Wipe and recreate the sandbox-local database
	bash scripts/dev-db.sh reset
smoke: ## Run the HTTP smoke test against a running API (API_URL, optional)
	bash scripts/smoke.sh
