SHELL := /bin/bash
PLUGINS := $(patsubst plugins/%/manifest.yaml,%,$(wildcard plugins/*/manifest.yaml))
UNRAID_HOST ?= unraid
UNRAID_CONFIG_DIR ?= /mnt/user/appdata/moviepilot-neo/config
MP_NEO_BIN ?= ../moviepilot-neo-go/bin/mp-neo
REGISTRY_BASE_URL ?= https://github.com/hanxuts/moviepilot-neo-go-plugins/releases/download/plugins-dist

.PHONY: help test test-race vet build-ui build-linux unraid-hot-plugins pack

help:
	@echo "MoviePilot-Neo-Go 官方插件仓构建目标："
	@echo "  make vet                - Go 静态检查"
	@echo "  make test               - 运行全部插件单元测试"
	@echo "  make test-race          - 运行全部插件 -race 竞态测试"
	@echo "  make build-ui           - 构建全部插件前端 ESM UI (index.mjs)"
	@echo "  make build-linux        - 交叉编译全部插件 (linux/amd64) 及 UI"
	@echo "  make unraid-hot-plugins - 秒级热推全部官方插件至 Unraid 生产容器"
	@echo "  make pack               - 本地使用 mp-neo plugin pack 打包四架构产物并签名"

vet:
	CGO_ENABLED=0 go vet ./...

test:
	CGO_ENABLED=0 go test -count=1 ./...

test-race:
	CGO_ENABLED=1 go test -race -count=1 ./...

build-ui:
	@for p in $(PLUGINS); do \
		echo "[ui] building plugins/$$p/ui ..."; \
		(cd "plugins/$$p/ui" && npm run build) || exit 1; \
	done

build-linux: build-ui
	@rm -rf bin/plugins-linux-amd64
	@for p in $(PLUGINS); do \
		id=$$(awk -F': *' '/^id:/{gsub(/\r|["'\'']/, "", $$2); print $$2; exit}' "plugins/$$p/manifest.yaml"); \
		bin=$$(awk -F': *' '/^binary:/{gsub(/\r|["'\'']/, "", $$2); print $$2; exit}' "plugins/$$p/manifest.yaml"); \
		test -n "$$id" && test -n "$$bin" || { echo "invalid manifest: plugins/$$p/manifest.yaml" >&2; exit 1; }; \
		mkdir -p "bin/plugins-linux-amd64/$$id/ui"; \
		CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o "bin/plugins-linux-amd64/$$id/$$bin" "./plugins/$$p" || exit 1; \
		cp "plugins/$$p/manifest.yaml" "bin/plugins-linux-amd64/$$id/"; \
		for extra in icon.png LICENSE COPYING.GPLv3 NOTICE; do \
			[ -f "plugins/$$p/$$extra" ] && cp "plugins/$$p/$$extra" "bin/plugins-linux-amd64/$$id/" || true; \
		done; \
		rm -rf "bin/plugins-linux-amd64/$$id/ui/dist" && cp -R "plugins/$$p/ui/dist" "bin/plugins-linux-amd64/$$id/ui/"; \
		for ui_file in panel.html iframe.css iframe.js; do \
			[ -f "plugins/$$p/ui/$$ui_file" ] && cp "plugins/$$p/ui/$$ui_file" "bin/plugins-linux-amd64/$$id/ui/" || true; \
		done; \
	done

unraid-hot-plugins: build-linux
	@ids=$$(ls -1 bin/plugins-linux-amd64 | tr '\n' ' '); \
	count=$$(ls -1 bin/plugins-linux-amd64 | wc -l | tr -d ' '); \
	echo "[unraid-hot-plugins] 正在同步 $$count 款插件 ($$ids) 至 $(UNRAID_HOST):$(UNRAID_CONFIG_DIR)/plugins/..."; \
	tar -C bin/plugins-linux-amd64 -cf - . | ssh $(UNRAID_HOST) "set -e; tar -C $(UNRAID_CONFIG_DIR)/plugins -xf - && for d in $$ids; do chown -R 99:100 $(UNRAID_CONFIG_DIR)/plugins/\$$d 2>/dev/null || true; done"
	@echo "[unraid-hot-plugins] 同步完成（在插件页重载或重启容器即生效）"

pack: build-ui
	@test -x "$(MP_NEO_BIN)" || (echo "缺少 mp-neo 打包工具: $(MP_NEO_BIN)，请在主仓执行 make build" >&2; exit 1)
	@test -f "$${HOME}/.config/moviepilot-neo/official-registry.ed25519" || (echo "缺少 Ed25519 私钥 ~/.config/moviepilot-neo/official-registry.ed25519" >&2; exit 1)
	@rm -rf dist && mkdir -p dist
	@for p in $(PLUGINS); do \
		"$(MP_NEO_BIN)" plugin pack \
			--out dist \
			--targets "linux/amd64,linux/arm64,linux/arm/v7,darwin/arm64" \
			--base-url "$(REGISTRY_BASE_URL)" \
			--registry registry.json \
			--registry-name "MoviePilot 官方插件源" \
			--sign-key "$${HOME}/.config/moviepilot-neo/official-registry.ed25519" \
			"plugins/$$p" || exit 1; \
	done
