import SwiftUI

struct GatewayView: View {
    let api: AirCatAPI
    let reload: Int
    let clientToken: String?

    @State private var gateway: GatewayState?
    @State private var error: Error?
    @State private var selection: String?
    @State private var adding = false
    @State private var setup = false
    @State private var revision = 0
    @State private var retry = 0

    private var selected: GatewayConnection? { gateway?.connections.first { $0.id == selection } }

    private var base: URL {
        if let publicUrl = gateway?.publicUrl.nonEmpty, let address = URL(string: publicUrl) { return address }
        return api.base
    }

    private var endpoint: URL { base.appending(component: "mcp") }

    var body: some View {
        Group {
            if let error {
                RequestState(error: error) { retry += 1 }
            } else if let gateway {
                HSplitView {
                    VStack(spacing: 0) {
                        ListCaption(title: "上游", count: gateway.connections.count)
                        Divider()
                        List(gateway.connections, selection: $selection) { connection in
                            VStack(alignment: .leading, spacing: 4) {
                                Text(connection.id).font(.callout.weight(.medium))
                                Text(label(for: connection)).font(.caption).foregroundStyle(.secondary)
                            }
                            .padding(.vertical, 5)
                            .tag(connection.id)
                        }
                        .listStyle(.plain)
                        .scrollContentBackground(.hidden)
                    }
                    .frame(minWidth: 175, idealWidth: 215, maxWidth: 250)
                    .background(Color.workbenchListBackground)
                    if let selected {
                        DetailPage {
                            DetailHeading(title: selected.id, subtitle: label(for: selected),
                                          icon: "point.3.connected.trianglepath.dotted")
                            LabeledContent("直连地址") {
                                gatewayLink(endpoint.appending(component: selected.id))
                            }
                            Divider()
                            DetailSection(title: "上游配置") {
                                GatewayEditor(api: api, connection: selected) { await load(preferred: $0) }
                                    .id("\(selected.id)-\(revision)")
                            }
                            Divider()
                            calls(gateway.calls ?? [])
                        }
                        .frame(minWidth: 420, maxWidth: .infinity, maxHeight: .infinity)
                    } else {
                        OnboardingState(title: "还没有上游", icon: "point.3.connected.trianglepath.dotted",
                                        message: "添加一个 HTTP MCP 服务，获取 AirCat 直连地址。",
                                        action: "添加上游", retry: { adding = true })
                            .frame(minWidth: 380, maxWidth: .infinity, maxHeight: .infinity)
                    }
                }
            } else {
                ProgressView("正在读取网关…").frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
        .toolbar {
            ToolbarItemGroup {
                Button { setup = true } label: { Label("接入客户端", systemImage: "link") }
                    .disabled(gateway == nil)
                Button { adding = true } label: { Label("添加上游", systemImage: "plus") }
                    .disabled(gateway == nil)
            }
        }
        .sheet(isPresented: $adding) {
            GatewayAddSheet(api: api) { await load(preferred: $0) }
        }
        .sheet(isPresented: $setup) {
            GatewaySetupSheet(endpoint: endpoint, clientToken: clientToken, hasToken: gateway?.hasClientToken == true)
        }
        .task(id: LoadKey(api: api, reload: reload, retry: retry)) { await load() }
    }

    private func label(for connection: GatewayConnection) -> String {
        if !connection.enabled { return "已停用" }
        if connection.credentialReady == false { return "等待配置凭据" }
        return "\(connection.toolCount ?? 0) 个工具"
    }

    private func gatewayLink(_ url: URL) -> some View {
        HStack(spacing: 6) {
            Text(url.absoluteString).font(.system(.callout, design: .monospaced)).textSelection(.enabled)
            Button { copyToClipboard(url.absoluteString) } label: { Image(systemName: "document.on.document") }
                .buttonStyle(.borderless).help("复制直连地址").accessibilityLabel("复制直连地址")
        }
    }

    private func calls(_ records: [GatewayCall]) -> some View {
        DetailSection(title: "网关调用记录") {
            if records.isEmpty { Text("暂无工具调用。").foregroundStyle(.secondary) }
            ForEach(records) { call in
                DetailRow(title: call.tool, subtitle: "\(displayGatewayDate(call.at)) · \(call.durationMs) ms",
                          value: call.outcome == "ok" ? "成功" : "失败", icon: "arrow.turn.down.right")
            }
        }
    }

    private func displayGatewayDate(_ value: String) -> String {
        let parser = ISO8601DateFormatter()
        parser.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        let date = parser.date(from: value) ?? ISO8601DateFormatter().date(from: value)
        return date?.formatted(date: .abbreviated, time: .standard) ?? value
    }

    private func load(preferred: String? = nil) async {
        error = nil
        do {
            let state: GatewayState = try await api.get(["v1", "mcp", "gateway"])
            gateway = state
            let id = preferred ?? selection
            selection = state.connections.first { $0.id == id }?.id ?? state.connections.first?.id
            if preferred == nil { revision += 1 }
        } catch where !Task.isCancelled {
            gateway = nil
            self.error = error
        } catch {}
    }

    private struct LoadKey: Equatable {
        let api: AirCatAPI
        let reload: Int
        let retry: Int
    }
}

private struct GatewayAddSheet: View {
    let api: AirCatAPI
    let onSave: (String) async -> Void
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                Text("添加 HTTP 上游").font(.headline)
                GatewayEditor(api: api, connection: nil, cancel: { dismiss() }) { id in
                    await onSave(id)
                    dismiss()
                }
            }
            .padding(22)
        }
        .frame(width: 520)
        .frame(maxHeight: 530)
    }
}

private struct GatewayEditor: View {
    let api: AirCatAPI
    let connection: GatewayConnection?
    var cancel: (() -> Void)? = nil
    let onSave: (String) async -> Void
    @State private var input: Input
    @State private var saved: Input
    @State private var probe: GatewayProbe?
    @State private var working = false
    @State private var feedback = ""
    @State private var feedbackIcon = "info.circle"

    private struct Input: Equatable {
        var id: String
        var url: String
        var tokenEnv: String
        var enabled: Bool

        init(_ connection: GatewayConnection?) {
            id = connection?.id ?? ""
            url = connection?.url ?? ""
            tokenEnv = connection?.tokenEnv ?? ""
            enabled = connection?.enabled ?? true
        }

        var complete: Bool { !id.trimmed.isEmpty && !url.trimmed.isEmpty }
        var json: [String: Any] {
            ["id": id.trimmed, "url": url.trimmed, "token_env": tokenEnv.trimmed, "enabled": enabled]
        }
    }

    init(api: AirCatAPI, connection: GatewayConnection?, cancel: (() -> Void)? = nil, onSave: @escaping (String) async -> Void) {
        self.api = api
        self.connection = connection
        self.cancel = cancel
        self.onSave = onSave
        _input = State(initialValue: Input(connection))
        _saved = State(initialValue: Input(connection))
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 13) {
            Form {
                if connection == nil { TextField("标识", text: $input.id, prompt: Text("devboard")) }
                TextField("上游 URL", text: $input.url, prompt: Text("https://example.com/mcp"))
                TextField("令牌环境变量", text: $input.tokenEnv, prompt: Text("可选"))
                    .help("填写 AirCat 服务环境中的变量名")
                Toggle("启用上游", isOn: $input.enabled)
            }
            .formStyle(.columns)
            .textFieldStyle(.roundedBorder)
            .disabled(working)
            HStack {
                if let cancel {
                    Button("取消", action: cancel).keyboardShortcut(.cancelAction)
                    Spacer()
                }
                Button("测试连接") { Task { await submit(test: true) } }
                    .disabled(!input.complete || working)
                Button(connection == nil ? "添加" : "保存") { Task { await submit(test: false) } }
                    .buttonStyle(.borderedProminent)
                    .disabled(!input.complete || working || input == saved)
                if working { ProgressView().controlSize(.small).padding(.leading, 5) }
            }
            if !feedback.isEmpty { InlineFeedback(message: feedback, symbol: feedbackIcon) }
            if let probe {
                DisclosureGroup("查看 \(probe.tools.count) 个工具") {
                    ScrollView {
                        VStack(alignment: .leading, spacing: 5) {
                            ForEach(probe.tools, id: \.self) { name in
                                Text(name).font(.system(.caption, design: .monospaced)).textSelection(.enabled)
                            }
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .frame(maxHeight: 210)
                    .padding(.top, 8)
                }
            }
        }
        .onChange(of: input) { _, _ in
            feedback = ""
            probe = nil
        }
    }

    private func submit(test: Bool) async {
        guard !working else { return }
        working = true
        defer { working = false }
        feedback = ""
        probe = nil
        do {
            if test {
                let result: GatewayProbe = try await api.send(["v1", "mcp", "probe"], json: input.json)
                probe = result
                feedback = "已读取 \(result.tools.count) 个工具、\(result.promptCount) 个提示、\(result.resourceCount) 项资源。"
                if let warnings = result.warnings, !warnings.isEmpty { feedback += "\n" + warnings.joined(separator: "\n") }
            } else {
                let result: GatewayConnection = try await api.send(["v1", "mcp", "connections", input.id.trimmed], method: "PUT", json: input.json)
                saved = input
                await onSave(result.id)
                feedback = "已保存"
            }
            feedbackIcon = "checkmark.circle"
        } catch {
            feedback = error.localizedDescription
            feedbackIcon = "exclamationmark.circle"
        }
    }
}

private struct GatewaySetupSheet: View {
    let endpoint: URL
    let clientToken: String?
    let hasToken: Bool
    @Environment(\.dismiss) private var dismiss
    @State private var client = "Pi"
    @State private var copied = ""

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            Text("接入 MCP 网关").font(.headline)
            Text(endpoint.absoluteString).font(.system(.callout, design: .monospaced)).textSelection(.enabled)
            Picker("客户端", selection: $client) {
                ForEach(["Pi", "Codex", "Cursor"], id: \.self) { Text($0).tag($0) }
            }
            .pickerStyle(.segmented)
            DetailSection(title: client == "Cursor" ? "MCP 配置" : "终端命令") {
                Text(config)
                    .font(.system(.callout, design: .monospaced)).textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading).padding(12)
                    .background(.quaternary.opacity(0.45), in: RoundedRectangle(cornerRadius: 8))
                Text(hasToken ? "先在客户端的启动环境设置 AGENTHUB_TOKEN。" : "先在 AirCat 服务设置 AGENTHUB_MCP_TOKEN，再配置客户端。")
                    .font(.callout).foregroundStyle(.secondary)
            }
            HStack {
                Button("复制配置") { copyToClipboard(config); copied = "已复制配置" }
                if let clientToken {
                    Button("复制客户端令牌") { copyToClipboard(clientToken); copied = "已复制令牌" }
                }
                if !copied.isEmpty { Text(copied).font(.caption).foregroundStyle(.secondary) }
                Spacer()
                Button("完成") { dismiss() }.keyboardShortcut(.defaultAction)
            }
        }
        .padding(24).frame(width: 530)
        .onChange(of: client) { _, _ in copied = "" }
    }

    private var config: String {
        if client == "Cursor" {
            let value = ["mcpServers": ["aircat": ["url": endpoint.absoluteString,
                                                     "headers": ["Authorization": "Bearer ${env:AGENTHUB_TOKEN}"]]]]
            guard let data = try? JSONSerialization.data(withJSONObject: value, options: [.prettyPrinted, .sortedKeys, .withoutEscapingSlashes])
            else { return "" }
            return String(decoding: data, as: UTF8.self)
        }
        let quoted = "'" + endpoint.absoluteString.replacingOccurrences(of: "'", with: "'\"'\"'") + "'"
        return "\(client.lowercased()) mcp add aircat --url \(quoted) --bearer-token-env-var AGENTHUB_TOKEN"
    }
}
