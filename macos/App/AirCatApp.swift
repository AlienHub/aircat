import AppKit
import SwiftUI

@main
struct AirCatApp: App {
    @StateObject private var service = LocalService()
    @State private var reload = 0
    @NSApplicationDelegateAdaptor(Lifecycle.self) private var lifecycle

    var body: some Scene {
        WindowGroup("AirCat", id: "workbench") {
            WorkbenchView(service: service, reload: reload)
                .frame(minWidth: 800, minHeight: 510)
                .task {
                    lifecycle.service = service
                    if service.state == .starting { await service.start() }
                }
        }
        .defaultSize(width: 1120, height: 740)
        .windowToolbarStyle(.unified)
        .commands {
            CommandGroup(replacing: .newItem) { }
            CommandGroup(after: .appInfo) {
                Button("在浏览器中打开") { NSWorkspace.shared.open(service.address) }
                    .disabled(!isReady)
                Button("打开数据目录") { NSWorkspace.shared.open(service.supportDirectory) }
            }
            CommandMenu("网关") {
                Button("重新加载工作台") { reload += 1 }
                    .keyboardShortcut("r")
                    .disabled(!isReady)
                Button("复制 MCP 地址") { copyToClipboard(service.address.appendingPathComponent("mcp").absoluteString) }
                    .disabled(!isReady)
                Button("复制客户端令牌") {
                    if let token = service.clientToken { copyToClipboard(token) }
                }
                .disabled(!isReady || service.clientToken == nil)
            }
        }
    }

    private var isReady: Bool {
        if case .ready = service.state { return true }
        return false
    }
}

@MainActor
private final class Lifecycle: NSObject, NSApplicationDelegate {
    weak var service: LocalService?

    func applicationWillTerminate(_ notification: Notification) {
        service?.stop()
    }
}
