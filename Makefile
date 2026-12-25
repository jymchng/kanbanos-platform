SHELL := /bin/bash
GO ?= go
export PATH := /home/z/tools/go/bin:$(PATH)

APP_NAME     := kanbanos
SERVER_PKG   := ./cmd/server
WORKER_PKG   := ./cmd/worker
MIGRATE_PKG  := ./cmd/migrate
MCP_PKG      := ./cmd/mcp-stdio
BRIDGE_PKG   := ./cmd/bridge
BIN_DIR      := ./bin
MIGRATIONS   := ./migrations

DATABASE_URL ?= postgres://kanbanos:kanbanos@localhost:5432/kanbanos?sslmode=disable
HTTP_ADDR    ?= :8080
AUTH_SECRET  ?= dev-secret-change-me

.PHONY: help build run worker migrate migrate-down seed test test-race vet lint tidy docker-up docker-down mcp-stdio web-install web-dev web-build

help:
	@echo "build       - compile all binaries into ./bin"
	@echo "run         - start the API server"
	@echo "worker      - start the background worker"
	@echo "migrate     - apply database migrations"
	@echo "test        - run go tests"
	@echo "test-race   - run go tests with race detector"
	@echo "vet         - go vet ./..."
	@echo "lint        - golangci-lint (if installed)"
	@echo "docker-up   - start postgres + server + worker + web via compose"
	@echo "web-install - npm install in web/"
	@echo "web-dev     - vite dev server"

build:
	mkdir -p $(BIN_DIR)
	$(GO) build -o $(BIN_DIR)/$(APP_NAME)-server ./cmd/server
	$(GO) build -o $(BIN_DIR)/$(APP_NAME)-worker ./cmd/worker
	$(GO) build -o $(BIN_DIR)/$(APP_NAME)-migrate ./cmd/migrate
	$(GO) build -o $(BIN_DIR)/$(APP_NAME)-mcp-stdio ./cmd/mcp-stdio
	$(GO) build -o $(BIN_DIR)/$(APP_NAME)-bridge ./cmd/bridge
	$(GO) build -o $(BIN_DIR)/$(APP_NAME)-access-report ./cmd/access-report

run:
	$(GO) run $(SERVER_PKG)

worker:
	$(GO) run $(WORKER_PKG)

migrate:
	$(GO) run $(MIGRATE_PKG) -database "$(DATABASE_URL)" up

migrate-down:
	$(GO) run $(MIGRATE_PKG) -database "$(DATABASE_URL)" down

seed:
	$(GO) run ./cmd/migrate -database "$(DATABASE_URL)" up

test:
	$(GO) test ./...

test-race:
	$(GO) test -race ./...

vet:
	$(GO) vet ./...

lint:
	golangci-lint run

tidy:
	$(GO) mod tidy

docker-up:
	docker compose up --build -d

docker-down:
	docker compose down -v

mcp-stdio:
	$(GO) run $(MCP_PKG) -database "$(DATABASE_URL)" -auth-secret "$(AUTH_SECRET)"

web-install:
	cd web && npm install

web-dev:
	cd web && npm run dev

web-build:
	cd web && npm run build
