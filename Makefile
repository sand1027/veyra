.PHONY: build test test-race lint vet run dev dev-backend dev-frontend \
        frontend-install frontend-test frontend-lint frontend-build \
        start start-backend start-frontend docker-up docker-down tidy

GO ?= go

## Backend

build: ## Build all Go binaries into ./bin
	$(GO) build -o bin/veyra-server ./cmd/veyra-server
	$(GO) build -o bin/veyra-cli ./cmd/veyra-cli

run: ## Run veyra-server directly (no Docker)
	$(GO) run ./cmd/veyra-server

test: ## Run Go unit/integration tests
	$(GO) test ./...

test-race: ## Run Go tests with the race detector
	$(GO) test -race ./...

vet:
	$(GO) vet ./...

lint: vet ## Alias for vet until golangci-lint config is added (Milestone 0 follow-up)

tidy:
	$(GO) mod tidy

## Frontend (dashboard/nextjs)

frontend-install:
	cd dashboard/nextjs && npm install

dev-frontend: frontend-install
	cd dashboard/nextjs && npm run dev

frontend-test:
	cd dashboard/nextjs && npx vitest run

frontend-lint:
	cd dashboard/nextjs && npx next lint

frontend-build:
	cd dashboard/nextjs && npm run build

## Combined local dev

dev: ## Run backend (go run) and frontend (next dev) together; Ctrl+C stops both
	$(MAKE) -j2 dev-backend dev-frontend

start: build frontend-build ## Run production builds of backend and frontend together
	$(MAKE) -j2 start-backend start-frontend

start-backend:
	./bin/veyra-server

start-frontend:
	cd dashboard/nextjs && npm run start

dev-backend: ## Run the backend with auto-restart disabled (plain go run)
	$(GO) run ./cmd/veyra-server

## Docker (optional, for local dev/testing only — see docker-compose.yml)

docker-up:
	docker compose up --build

docker-down:
	docker compose down -v
