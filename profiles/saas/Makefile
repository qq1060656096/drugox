.PHONY: help run consumer build test test-integration lint fmt fmt-check vet check tidy lang docker-build up down logs migrate migrate-status

# 应用名：编译出的可执行文件名和 Docker 镜像名
APP_NAME := drugox-saas

# 开发工具固定版本，装到项目的 ./bin，不依赖全局环境
BIN := $(CURDIR)/bin
AIR_VERSION := v1.67.5
AIR := $(BIN)/air
GOLANGCI_LINT_VERSION := v2.16.0
GOLANGCI_LINT := $(BIN)/golangci-lint

# 集成测试连接的 MySQL（DSN 不带库名）和 Redis，默认是 docker compose 启动的容器；
# Kafka 用测试进程里的 kfake（franz-go 自带的假 Kafka），不用启动 compose 里的 kafka。
# 改过 .env 里的 MYSQL_PORT、REDIS_PORT 时在命令行传入：make test-integration MYSQL_PORT=23306
MYSQL_PORT ?= 13306
REDIS_PORT ?= 16379
TEST_MYSQL_DSN ?= root:drugox@tcp(127.0.0.1:$(MYSQL_PORT))/?parseTime=true
TEST_REDIS_ADDR ?= 127.0.0.1:$(REDIS_PORT)

.DEFAULT_GOAL := help

## help: Show help
help:
	@echo "Usage: make <target>"
	@echo ""
	@sed -n 's/^## //p' $(MAKEFILE_LIST) | column -t -s ':'

## up: Start MySQL, Redis, Kafka, the app and the consumers in the background (docker compose) and wait until they are healthy
up:
	docker compose up -d --wait

## down: Stop and remove the containers (volumes are kept)
down:
	docker compose down

## logs: Follow the container logs
logs:
	docker compose logs -f

## run: Run on the host with hot reload (installs air into ./bin on first run)
run:
	@test -x $(AIR) || GOBIN=$(BIN) go install github.com/air-verse/air@$(AIR_VERSION)
	$(AIR) -c .air.toml

## consumer: Run all queue consumers on the host without hot reload (Ctrl-C to stop)
consumer:
	go run ./cmd/app queue consumer run --all

## migrate: Apply the pending database migrations, then create the missing topics and consumer groups (docker compose)
migrate:
	docker compose run --rm migrate

## migrate-status: Show the migration status of each database on the compose MySQL
migrate-status:
	docker compose run --rm migrate go run ./cmd/app migrate status

## build: Build the executable into ./bin
build:
	go build -trimpath -o bin/$(APP_NAME) ./cmd/app

## test: Run unit tests
test:
	go test -race -count=1 ./...

## test-integration: Run integration tests (starts MySQL and Redis in docker compose first)
test-integration:
	docker compose up -d --wait mysql redis
	DRUGOX_TEST_MYSQL_DSN='$(TEST_MYSQL_DSN)' DRUGOX_TEST_REDIS_ADDR='$(TEST_REDIS_ADDR)' go test -tags integration -race -count=1 ./...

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
