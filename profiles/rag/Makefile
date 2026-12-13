.PHONY: help run build test lint fmt fmt-check vet check tidy lang docker-build

# 应用名：编译出的可执行文件名和 Docker 镜像名
APP_NAME := drugox-rag

# 开发工具固定版本，装到项目的 ./bin，不依赖全局环境
BIN := $(CURDIR)/bin
AIR_VERSION := v1.67.5
AIR := $(BIN)/air
GOLANGCI_LINT_VERSION := v2.16.0
GOLANGCI_LINT := $(BIN)/golangci-lint

.DEFAULT_GOAL := help

.PHONY: up down migrate test-integration

## up: Start the local PostgreSQL database with pgvector
up:
	docker compose up -d --wait postgres

## down: Stop containers and keep their data
down:
	docker compose --profile models down

## migrate: Apply pending migrations
migrate:
	go run ./cmd/app migrate up

## test-integration: Test against a local pgvector database
test-integration: up
	DRUGOX_TEST_POSTGRES_DSN="$${DRUGOX_TEST_POSTGRES_DSN:-postgres://rag:rag_dev@127.0.0.1:15432/postgres?sslmode=disable}" go test -tags integration -race -count=1 ./...

## help: Show help
help:
	@echo "Usage: make <target>"
	@echo ""
	@sed -n 's/^## //p' $(MAKEFILE_LIST) | column -t -s ':'

## run: Run with hot reload (installs air into ./bin on first run)
run:
	@test -x $(AIR) || GOBIN=$(BIN) go install github.com/air-verse/air@$(AIR_VERSION)
	$(AIR) -c .air.toml

## build: Build the executable into ./bin
build:
	go build -trimpath -o bin/$(APP_NAME) ./cmd/app

## test: Run unit tests
test:
	go test -race -count=1 ./...

## lint: Run golangci-lint (installs it into ./bin on first run)
lint:
	@test -x $(GOLANGCI_LINT) || GOBIN=$(BIN) go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)
	$(GOLANGCI_LINT) run ./...

## fmt: Format code
fmt:
	gofmt -w .

## fmt-check: Check code formatting
fmt-check:
	@out="$$(gofmt -l .)"; if [ -n "$$out" ]; then echo "These files need gofmt:"; echo "$$out"; exit 1; fi

## vet: Run static checks
vet:
	go vet ./...

## check: Pre-commit checks (format + vet + lint + unit tests)
check: fmt-check vet lint test

## tidy: Tidy go.mod and go.sum
tidy:
	go mod tidy

## lang: Extract translatable text from the source and update the translation files of each module
lang:
	go run ./cmd/app lang extract

## docker-build: Build the production image (the image name is the app name)
docker-build:
	docker build -t $(APP_NAME) .
