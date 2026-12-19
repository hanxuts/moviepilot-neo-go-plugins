# MoviePilot-Neo-Go 官方插件仓库

本仓库是 [4Nest/moviepilot-neo-go](https://github.com/4Nest/moviepilot-neo-go) 的独立官方插件库与去中心化分发源（Registry），与主程序仓库完全隔离。

## 插件源地址

- **索引地址**：`https://raw.githubusercontent.com/4Nest/moviepilot-neo-go-plugins/main/registry.json`
- **Ed25519 签名**：`https://raw.githubusercontent.com/4Nest/moviepilot-neo-go-plugins/main/registry.json.sig`
- **多架构分发包**：GitHub Release [`plugins-dist`](https://github.com/4Nest/moviepilot-neo-go-plugins/releases/tag/plugins-dist)（支持 `linux/amd64`、`linux/arm64`、`linux/arm/v7`、`darwin/arm64`）

## 插件列表

| 插件目录 | 插件 ID | 功能简介 |
| --- | --- | --- |
| `plugins/curetmdbanime` | `CureTMDbAnime` | TMDb 番剧自动分季、搜索/订阅/整理季集纠正与映射审计 |

`CureTMDbAnime` 需要主程序支持 `metadata.tmdb` 与 `media.correct` Hook；旧版主程序不会启用该插件。

## 本地开发与校验

```bash
# 安装前端构建依赖（仅 Vite + TypeScript，不打包 React）
npm install

# 后端静态检查与竞态测试
make vet && make test-race

# 构建全部插件前端 ESM UI（index.mjs）
make build-ui
```

## 发布新版本插件

在 GitHub Actions 手动触发 **`Publish Official Plugins`**（`.github/workflows/publish-plugins.yml`）：
- 自动编译 UI、交叉打包 4 架构 `.tar.gz` 上传至 `plugins-dist` Release；
- 使用仓库 Secret `PLUGIN_REGISTRY_SIGNING_KEY` 重新签署 `registry.json` 与 `registry.json.sig` 并发起更新 PR。
