import SwiftUI

struct AgentPackageDetailView: View {
    let api: AirCatAPI
    let reload: Int
    let package: HubPackage
    let working: Bool
    let feedback: String
    let close: () -> Void
    let deploy: (AgentVersion) -> Void
    let export: (AgentVersion, AgentArchive) -> Void

    @State private var selectedVersion: String?
    @State private var definition: AgentDefinition?
    @State private var failure: Error?
    @State private var retry = 0

    private var version: AgentVersion {
        package.versions.first { $0.version == selectedVersion } ?? package.latest
    }

    var body: some View {
        DetailPage {
            Button(action: close) { Label("所有 Agent 包", systemImage: "chevron.left") }
                .buttonStyle(.borderless)
                .keyboardShortcut(.cancelAction)
            DetailHeading(title: package.id, subtitle: version.description, icon: "shippingbox")
            HStack {
                Picker("版本", selection: $selectedVersion) {
                    ForEach(package.versions) { Text($0.version).tag(Optional($0.version)) }
                }
                .fixedSize()
                Spacer()
                Button {
                    deploy(version)
                } label: {
                    Label("部署到 Compose", systemImage: "square.stack.3d.up")
                }
                AgentArchiveMenu(version: version, working: working) { export(version, $0) }
                    .fixedSize()
            }
            if !feedback.isEmpty { InlineFeedback(message: feedback, symbol: "checkmark.circle") }
            Divider()
            if let definition, definition.manifest.id == version.id {
                contents(definition)
            } else if let failure {
                RequestState(error: failure) { retry += 1 }
                    .frame(maxWidth: .infinity, minHeight: 180)
            } else {
                ProgressView("正在读取版本…")
                    .frame(maxWidth: .infinity, minHeight: 180)
            }
        }
        .onAppear { selectedVersion = package.latest.version }
        .onChange(of: package.versions) { _, versions in
            if !versions.contains(where: { $0.version == selectedVersion }) { selectedVersion = package.latest.version }
        }
        .task(id: DetailKey(api: api, package: version.id, reload: reload, retry: retry)) {
            await load(version)
        }
    }

    @ViewBuilder private func contents(_ definition: AgentDefinition) -> some View {
        DetailSection(title: "Skills") {
            let skills = definition.skills ?? []
            if skills.isEmpty { Text("此版本没有 Skills。").foregroundStyle(.secondary) }
            ForEach(skills, id: \.self) { path in
                DetailRow(title: path, icon: "doc.text")
            }
        }
        Divider()
        DetailSection(title: "MCP") {
            let servers = definition.mcp.mcpServers
            if servers.isEmpty { Text("此版本没有 MCP 配置。").foregroundStyle(.secondary) }
            ForEach(servers.keys.sorted(), id: \.self) { id in
                DetailRow(title: id, subtitle: servers[id]?.address ?? "", icon: "point.3.connected.trianglepath.dotted")
            }
        }
        Divider()
        DetailSection(title: "角色指令") {
            Text(definition.role)
                .font(.system(.callout, design: .monospaced))
                .textSelection(.enabled)
                .lineSpacing(4)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(14)
                .background(.quaternary.opacity(0.4), in: RoundedRectangle(cornerRadius: 8))
        }
    }

    private func load(_ version: AgentVersion) async {
        definition = nil
        failure = nil
        do {
            definition = try await api.get(version.path)
        } catch where !Task.isCancelled {
            failure = error
        } catch {}
    }

    private struct DetailKey: Equatable {
        let api: AirCatAPI
        let package: String
        let reload: Int
        let retry: Int
    }
}
