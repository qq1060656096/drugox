.PHONY: help run consumer migrate migrate-status build test lint fmt fmt-check vet check tidy lang docker-build

# 应用名：编译出的可执行文件名和 Docker 镜像名
APP_NAME := drugox-queue

# 图书和队列都存在 SQLite 里，驱动（mattn/go-sqlite3）要 cgo，需要 C 编译器。这里明确打开：
# 找不到 C 编译器时 go 会自动关掉 cgo 并照样编译成功，程序要到打开数据库时才报错；打开后编译阶段就会报错。
export CGO_ENABLED := 1

# 开发工具固定版本，装到项目的 ./bin，不依赖全局环境
BIN := $(CURDIR)/bin
AIR_VERSION := v1.67.5
AIR := $(BIN)/air
GOLANGCI_LINT_VERSION := v2.16.0
GOLANGCI_LINT := $(BIN)/golangci-lint

.DEFAULT_GOAL := help

## help: Show help
help:
	@echo "Usage: make <target>"
	@echo ""
	@sed -n 's/^## //p' $(MAKEFILE_LIST) | column -t -s ':'

## run: Run with hot reload (installs air into ./bin on first run)
run:
	@test -x $(AIR) || GOBIN=$(BIN) go install github.com/air-verse/air@$(AIR_VERSION)
	$(AIR) -c .air.toml

## consumer: Run the consumers of all consumer groups until Ctrl-C, in another terminal (no hot reload; restart after changing code)
consumer:
	go run ./cmd/app queue consumer run --all

## migrate: Create runtime/, apply application and queue migrations, then create the configured topics and consumer groups
migrate:
	@mkdir -p runtime
	go run ./cmd/app migrate up
	go run ./cmd/app queue topic create --all
	go run ./cmd/app queue consumer create --all

## migrate-status: Show the migration status of both SQLite databases
migrate-status:
	@mkdir -p runtime
	go run ./cmd/app migrate status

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
