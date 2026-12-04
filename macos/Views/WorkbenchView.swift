import SwiftUI

private enum WorkbenchPage: String, CaseIterable, Identifiable {
    case agents = "助手库"
    case gateway = "MCP 网关"
    case compose = "Compose 部署"
    case runs = "运行记录"

    var id: Self { self }
    var title: String { self == .agents ? "Agent Hub" : rawValue }

    var icon: String {
        switch self {
        case .agents: "square.grid.2x2"
        case .gateway: "point.3.connected.trianglepath.dotted"
        case .compose: "square.stack.3d.up"
        case .runs: "clock.arrow.circlepath"
        }
    }
}

struct WorkbenchView: View {
    @ObservedObject var service: LocalService
    let reload: Int
    @AppStorage("selectedWorkbenchPage") private var savedPage = WorkbenchPage.agents
    @State private var selection: WorkbenchPage? = .agents
    @State private var credentials = false
    @State private var overrideToken: String?
    @State private var deploymentSelection: String?

    var body: some View {
        switch service.state {
        case .starting:
            ProgressView("正在启动 AirCat…")
                .frame(maxWidth: .infinity, maxHeight: .infinity)
        case .ready(let session):
            workbench(api: AirCatAPI(base: session.address, token: overrideToken ?? service.managementToken))
        case .failed(let message):
            OnboardingState(title: "连接 AirCat 失败", icon: "network.slash", message: message,
                            action: "重新连接", retry: { Task { await service.start() } })
        }
    }

    private func workbench(api: AirCatAPI) -> some View {
        NavigationSplitView {
            List(WorkbenchPage.allCases, selection: $selection) { page in
                Label(page.title, systemImage: page.icon).tag(page)
            }
            .listStyle(.sidebar)
            .navigationSplitViewColumnWidth(min: 168, ideal: 188, max: 240)
            .safeAreaInset(edge: .bottom) {
                Label("本机服务", systemImage: "circle.fill")
                    .font(.caption).foregroundStyle(.secondary)
                    .imageScale(.small)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.horizontal, 17).padding(.vertical, 11)
                    .accessibilityLabel("本机 AirCat 服务已连接")
            }
        } detail: {
            let page = selection ?? savedPage
            Group {
                switch page {
                case .agents:
                    AgentLibraryView(api: api, reload: reload) { version in
                        deploymentSelection = version.id
                        selection = .compose
                    }
                case .gateway:
                    GatewayView(api: api, reload: reload, clientToken: service.clientToken)
                case .compose:
                    ComposeView(api: api, reload: reload, initialPackage: deploymentSelection)
                case .runs:
                    RunsView(api: api, reload: reload)
                }
            }
            .navigationTitle(page.title)
            .toolbar {
                ToolbarItem(placement: .secondaryAction) {
                    Button { credentials = true } label: { Label("管理令牌", systemImage: "key") }
                }
            }
        }
        .navigationSplitViewStyle(.balanced)
        .tint(.airCatBlue)
        .environment(\.openAirCatCredentials) { credentials = true }
        .onAppear { selection = savedPage }
        .onChange(of: selection) { _, page in if let page { savedPage = page } }
        .sheet(isPresented: $credentials) {
            CredentialsSheet(hasSavedToken: service.managementToken != nil, token: $overrideToken)
        }
    }
}

private struct CredentialsSheet: View {
    let hasSavedToken: Bool
    @Binding var token: String?
    @State private var input = ""
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        VStack(alignment: .leading, spacing: 18) {
            Text("管理令牌").font(.headline)
            Text("用于管理当前 AirCat 服务。本次打开 AirCat 期间有效。")
                .foregroundStyle(.secondary)
            SecureField("管理令牌", text: $input)
                .textFieldStyle(.roundedBorder)
            HStack {
                if token != nil {
                    Button(hasSavedToken ? "使用本机令牌" : "清除令牌") { token = nil; dismiss() }
                }
                Spacer()
                Button("取消") { dismiss() }.keyboardShortcut(.cancelAction)
                Button("连接") { token = input.trimmed; dismiss() }
                    .keyboardShortcut(.defaultAction).disabled(input.trimmed.isEmpty)
            }
        }
        .padding(24).frame(width: 370)
    }
}
