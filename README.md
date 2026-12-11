# AirCat

AirCat 是一个本机 MCP 网关。它连接本机或远程的 Streamable HTTP MCP 服务，通过一个地址向 Pi、Codex、Cursor 等 MCP 客户端暴露工具、提示和资源。

## 启动网关

macOS 版 AirCat.app 内置 Tauri + React 工作台和 Go 服务。打开后直接进入 MCP 网关，接入现有本机服务或启动内置服务。桌面构建需要 Node.js 22.12+、npm、Rust、Xcode 命令行工具和 Go。

```sh
rustup target add aarch64-apple-darwin x86_64-apple-darwin
./script/build_and_run.sh --package
./script/build_and_run.sh --install
```

自托管 Go 服务需要 Go 1.25 或更新版本。为管理接口和 MCP 客户端设置两个不同的令牌，然后运行：

```sh
go build -o /tmp/aircat .
/tmp/aircat serve -listen 127.0.0.1:18888 -data "$HOME/.local/share/aircat"
```

浏览器打开 `http://127.0.0.1:18888/` 即可管理网关。桌面版还支持复制本机客户端令牌，以及为 Pi、Codex 和 Cursor 写入用户级 MCP 配置。

## 接入上游和客户端

1. 在「上游连接」添加本机地址，例如 `http://127.0.0.1:3000/mcp`，或添加远程 Streamable HTTP 地址。需要认证时，选择服务端环境变量或使用支持的系统钥匙串。可以先测试连接，再保存并启用。
2. 客户端使用「网关接入」显示的 `/mcp` 地址和 `AGENTHUB_MCP_TOKEN` 对应的 Bearer 令牌。聚合工具以连接标识为前缀，例如 `devboard__task_get`。
3. 需要访问单个上游的原始名称、会话和事件流时，使用 `/mcp/<连接标识>`。可以在上游行复制该地址，客户端仍使用同一个网关令牌。

上游目录约每 30 秒在后台刷新。探测失败时保留最近一次成功读取的目录。聚合调用复用无状态上游的 MCP 客户端；有状态上游使用隔离会话。网关页面显示上游检查状态和最近 50 次聚合工具调用的耗时、失败原因与 P95。

## 服务配置

| 环境变量 | 用途 |
| --- | --- |
| `AGENTHUB_ADMIN_TOKEN` | 管理上游、检查状态和测试连接 |
| `AGENTHUB_MCP_TOKEN` | 客户端访问聚合地址及单上游直连地址 |
| `AGENTHUB_PUBLIC_URL` | 可选的对外接入地址，例如私有 HTTPS 入口 |

服务默认监听回环地址。需要让其他设备接入时，可设置私有 HTTPS 入口和 `AGENTHUB_PUBLIC_URL`。监听非回环地址时必须配置管理令牌和网关令牌。上游配置保存在数据目录的 `mcp-gateway.json`，由服务环境提供的上游凭据继续通过环境变量读取。

运行 `go test -race ./...` 验证服务。运行 `go test -run '^$' -bench '^BenchmarkGatewayTool$' -benchmem` 复跑网关基准。

Agent Hub 属于后续规划，原实现归档在 `_archive/agent-hub/`。
