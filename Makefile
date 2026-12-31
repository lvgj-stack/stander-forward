# 统一入口：人和 agent 都用这些命令开发与自检。改完代码先跑 `make check`。
.DEFAULT_GOAL := help
GO_MODULES := controller

.PHONY: help check gen gen-check test vet build web-check script-check fmt dal dev-controller dev-web

help: ## 列出可用命令
	@grep -hE '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN{FS=":.*?## "}{printf "  \033[36m%-16s\033[0m %s\n", $$1, $$2}'

check: gen-check vet test build web-check script-check ## 提交前必须通过：生成物最新 + vet + 单测 + 构建 + 前端类型检查 + 安装脚本测试

gen: ## 由 controller/pkg/api/spec 重新生成 docs/api.md 与 web/src/api/actions.gen.ts
	cd controller && go generate ./pkg/api/spec

gen-check: gen ## 生成物与 spec 一致（CI 中若有 diff 即失败）
	@git diff --exit-code -- docs/api.md web/src/api/actions.gen.ts || (echo "生成物已更新，请提交上述 diff" && exit 1)

vet: ## go vet + gofmt 检查
	@for m in $(GO_MODULES); do (cd $$m && go vet ./... ) || exit 1; done
	@out=$$(gofmt -l $(GO_MODULES) | grep -v '\.gen\.go$$' || true); if [ -n "$$out" ]; then echo "需要 gofmt:"; echo "$$out"; exit 1; fi

.PHONY: assistant-eval
assistant-eval: ## 运维助手离线评估：模型回放、权限、并发与 MCP
	cd controller && go test -count=1 -race ./pkg/assistant/...

test: ## Go 单元测试（不依赖数据库 / 网络）
	@for m in $(GO_MODULES); do (cd $$m && go test ./... ) || exit 1; done

build: ## 编译 Go 模块，并按 release 的目标平台（linux amd64 / arm64）完整链接 agent 二进制
	@for m in $(GO_MODULES); do (cd $$m && go build ./... ) || exit 1; done
	@# go build ./... 不做链接；依赖里引用 Go 内部符号（如旧版 sonic）只在链接、且只在特定架构上报错
	@for a in amd64 arm64; do (cd controller && CGO_ENABLED=0 GOOS=linux GOARCH=$$a go build -o /dev/null .) || exit 1; done

web-check: ## 前端类型检查
	cd web && ( [ -d node_modules ] || pnpm install --frozen-lockfile ) && pnpm typecheck

SCRIPTS := controller/scripts/install.sh controller/scripts/install_test.sh

script-check: ## agent 安装脚本：bash -n + shellcheck（未安装时跳过）+ 场景测试
	@for f in $(SCRIPTS); do bash -n $$f || exit 1; done
	@if command -v shellcheck >/dev/null 2>&1; then shellcheck $(SCRIPTS); else echo "未安装 shellcheck，跳过（CI 会执行）"; fi
	bash controller/scripts/install_test.sh

fmt: ## gofmt 全部 Go 代码
	gofmt -w $(GO_MODULES)

dal: ## 按表结构重新生成 controller/pkg/model（需要 MySQL，读取 STANDER_DB_USER / STANDER_DB_PASSWORD / STANDER_DB_ADDR）
	cd controller/dal/cmd && go run . # 生成器的输出路径相对于 dal/cmd

dev-controller: ## 本地运行控制面 + 控制台接口（etc/stander.yaml；未设置 JWT_SIGNING_KEY 时使用仅限本地的开发密钥）
	@set -e; config="$$HOME/.config/stander/assistant.env"; \
	if [ -f "$$config" ] && [ -z "$${STANDER_ASSISTANT+x}$${STANDER_ASSISTANT_URL+x}$${STANDER_ASSISTANT_KEY+x}$${STANDER_ASSISTANT_MODEL+x}" ]; then \
		. "$$config"; \
	fi; \
	cd controller && JWT_SIGNING_KEY=$${JWT_SIGNING_KEY:-local-dev-only} go run . -c etc/stander.yaml

dev-web: ## 本地运行前端（默认代理到 localhost:8123）
	cd web && pnpm dev
