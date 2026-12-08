BINARY          := code-pipeline
FRONTEND_DIR    := frontend
DIST_DIR        := $(FRONTEND_DIR)/dist
NODE_MODULES    := $(FRONTEND_DIR)/node_modules

DEFAULT_VERSION := v1.0.0
include ../code-common/build-utils/version.mk

COMMON_DIR      := ../code-common/frontend/src
COMMON_SRCS     := $(shell find $(COMMON_DIR) -type f 2>/dev/null)

# 自动收集前端与后端源码依赖
FRONTEND_SRCS   := $(shell find $(FRONTEND_DIR) -type f -not -path "*/node_modules/*" -not -path "*/dist/*" 2>/dev/null) $(COMMON_SRCS)
BACKEND_SRCS    := $(shell find . -type f \( -name "*.go" -o -name "go.mod" -o -name "go.sum" \) -not -path "*/$(FRONTEND_DIR)/*" -not -path "*/.git/*")

.PHONY: all install build release check-clean-git frontend backend dev clean clean-bin lint preview run test test-db-gc gitlab-proxy

# 默认运行目标
all: build

# 校验 Git 工作区干净（用于 CI / 生产发布构建，禁止产出 -dirty 二进制）
check-clean-git:
	@if [ -n "$(GIT_DIRTY)" ]; then \
		echo "ERROR: Git working tree is dirty ($(COMMIT)); commit or stash changes before release build." >&2; \
		git status --short >&2; \
		exit 1; \
	fi

# 完整打包构建
build: $(BINARY)

# 生产发布构建（强制要求干净 Git 工作区）
release: check-clean-git build

# 依赖安装 (node_modules)
install: $(NODE_MODULES)

$(NODE_MODULES): $(FRONTEND_DIR)/package.json
	@echo "Installing frontend dependencies..."
	cd $(FRONTEND_DIR) && npm install --no-package-lock
	@touch $(NODE_MODULES)

# 编译构建前端静态资产 (dist/)
frontend: $(DIST_DIR)

$(DIST_DIR): $(NODE_MODULES) $(FRONTEND_SRCS)
	@echo "Building frontend..."
	cd $(FRONTEND_DIR) && npm run build
	@touch $(DIST_DIR)

# 编译后端可执行文件
backend: $(BINARY)

$(BINARY): $(BACKEND_SRCS) $(DIST_DIR)
	@if [ -n "$(GIT_DIRTY)" ]; then \
		echo "WARNING: building dirty development binary ($(VERSION)); use 'make release' for clean production builds."; \
	fi
	@echo "Building Go backend..."
	go build -ldflags "$(VERSION_LDFLAGS)" -o $(BINARY)

# 编译 GitLab 本地转换代理
gitlab-proxy:
	@echo "Building gitlab-proxy..."
	go build -o gitlab-proxy/gitlab-proxy ./gitlab-proxy

# 快捷启动命令
run: build
	@echo "Starting $(BINARY)..."
	./$(BINARY)

# 启动本地开发调试服务器
dev: $(NODE_MODULES)
	@echo "Starting dev server..."
	cd $(FRONTEND_DIR) && npm run dev

# 执行代码风格与语法检查
lint: $(NODE_MODULES)
	@echo "Running frontend typecheck, ESLint & OverlayGuard..."
	cd $(FRONTEND_DIR) && ./node_modules/.bin/tsc --noEmit --incremental --tsBuildInfoFile node_modules/.tmp/tsconfig.tsbuildinfo && npm run lint
	node ../code-common/scripts/check-overlay-guard.mjs $(FRONTEND_DIR)/src

# 启动本地生产预览
preview: $(DIST_DIR)
	@echo "Starting production preview..."
	cd $(FRONTEND_DIR) && npm run preview

# 运行单元测试（支持在未构建 frontend/dist 前独立执行，并强制检查 gofmt/go vet）
test:
	@clean_dist=0; \
	if [ ! -d "$(DIST_DIR)" ]; then \
		mkdir -p "$(DIST_DIR)" && touch "$(DIST_DIR)/.embed_placeholder"; \
		clean_dist=1; \
	fi; \
	cleanup() { if [ "$$clean_dist" = "1" ]; then rm -rf "$(DIST_DIR)"; fi; }; \
	trap cleanup EXIT; \
	unformatted=$$(gofmt -l . | grep -v '^$(FRONTEND_DIR)/' || true); \
	if [ -n "$$unformatted" ]; then \
		echo "gofmt check failed on:"; echo "$$unformatted"; exit 1; \
	fi; \
	pkgs=$$(go list ./... | grep -v '/$(FRONTEND_DIR)/'); \
	go vet $$pkgs && go test -v -count=1 $$pkgs
	cd $(FRONTEND_DIR) && npm test

# 清理构建产物
clean:
	@echo "Cleaning build artifacts..."
	rm -rf $(DIST_DIR) $(BINARY) gitlab-proxy/gitlab-proxy

# 仅清理后端二进制（保留 frontend/dist 供增量复用）
clean-bin:
	@echo "Cleaning backend binaries..."
	rm -f $(BINARY) gitlab-proxy/gitlab-proxy

# 清理异常中断残留的孤儿测试库（code_test_*）
test-db-gc:
	@bash ../code-common/scripts/test-db-gc.sh
