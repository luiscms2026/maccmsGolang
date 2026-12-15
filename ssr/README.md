# ssr — 前台 SSR 渲染骨架（最小可运行）

独立 Go module，Go 1.26.12，仅标准库（`net/http`、`html/template`、`embed`）。
这是 **最小骨架**，用于验证 SSR 链路：前台内部页面 API → 类型化页面模型 →
`html/template` 服务端渲染，以及断 API 时的受控失败。

## 边界

- 只调前台内部页面 API（`POST /internal/v1/pages/resolve`），不直连业务库、
  Valkey、后台管理接口或 PHP 服务；无任何 DB 凭据。
- 模板为嵌入在模块内的受信资源，不执行用户代码；`html/template` 逐字段上下文转义，
  首屏内容与分页不依赖 JS。
- 配置经 flag / 环境变量注入，不读取 `.env`。

## 结构

```
ssr/
  cmd/ssr/main.go             入口，flag/env 配置
  internal/page/              类型化页面模型（client 与 renderer 共享）
  internal/pageapi/           前台内部页面 API 客户端（只此一处网络依赖）
  internal/render/            html/template 渲染 + 嵌入模板
  internal/render/templates/  page.html
  internal/ssr/               HTTP handler：resolve → redirect / hit 回放 / miss 渲染
```

## 运行

```sh
# 默认 API 地址 http://127.0.0.1:8081（见 SSR_INTERNAL_API_BASE）
go run ./cmd/ssr -addr :8080
```

## 测试

```sh
go test ./...
```

用例：合成标题服务端渲染并转义（含 `<`/`>`/`&` 与嵌入标记注入防护）、
canonical 与无 JS 分页；断 API（连接拒绝与上游 500）返回 502 受控错误页，
不泄漏内部细节，带 `X-Trace-Id`；redirect 透传；hit 逐字节回放。

## 明确不在本次骨架内

- `POST /internal/v1/pages/cache` 回写与缓存许可判定（在服务端）。
- 会员/预览上下文、多主题资源版本、富文本净化等，留待 M3 按契约补齐。
