.PHONY: build run dev docker-build docker-run clean test help build-extended build-k8s slim

APP_NAME := lazy-auto-ops
VERSION := 1.0.0

# 标准构建（默认仅核心插件）
# 依赖 Go 1.16+ 的 //go:build 与 // +build 注释机制。
build: deps
	@echo "== 标准构建：核心插件 =="
	go build -tags "" -ldflags="-s -w" -o bin/$(APP_NAME) ./cmd/server

# 扩展构建：核心 + extended 插件
build-extended:
	@echo "== 扩展构建：核心 + extended 插件 =="
	go build -tags "extended" -ldflags="-s -w" -o bin/$(APP_NAME)-extended ./cmd/server

# K8s 构建：含 K8s 相关插件（默认核心 + extended + k8s）
build-k8s:
	@echo "== K8s 构建：核心 + extended + k8s =="
	go build -tags "k8s,extended" -ldflags="-s -w" -o bin/$(APP_NAME)-k8s ./cmd/server

# Slim 构建：最小构建（仅核心 + alert + cmdb + monitor）
slim:
	@echo "== Slim 构建：最小构建 =="
	go build -tags "slim" -ldflags="-s -w" -o bin/$(APP_NAME)-slim ./cmd/server

dev:
	go run ./cmd/server

build-linux:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o bin/$(APP_NAME)-linux-amd64 ./cmd/server

docker-build:
	docker build -t $(APP_NAME):$(VERSION) .

docker-build-amd64:
	docker buildx build --platform linux/amd64 -t $(APP_NAME):$(VERSION)-amd64 --load .

docker-up:
	cd deploy/docker && docker-compose up -d

docker-down:
	cd deploy/docker && docker-compose down

clean:
	rm -rf bin/
	rm -rf data/*.db

test:
	go test -v ./...

deps:
	go mod download
	go mod tidy

help:
	@echo "可用命令:"
	@echo "  make dev           - 本地开发运行"
	@echo "  make build         - 标准构建（核心插件）"
	@echo "  make build-extended - 扩展构建（含所有插件）"
	@echo "  make build-k8s     - 含 K8s 插件"
	@echo "  make slim          - 最小构建（仅核心 + alert + cmdb + monitor）"
	@echo "  make build-linux   - 构建 Linux x86 二进制"
	@echo "  make docker-build  - 构建 Docker 镜像"
	@echo "  make docker-up     - Docker Compose 启动"
	@echo "  make docker-down   - Docker Compose 停止"
	@echo "  make clean         - 清理构建产物"
	@echo "  make test          - 运行测试"
	@echo "  make deps          - 下载/整理依赖"
