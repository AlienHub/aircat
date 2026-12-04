import AppKit
import SwiftUI
import UniformTypeIdentifiers

struct AgentLibraryView: View {
    let api: AirCatAPI
    let reload: Int
    let deploy: (AgentVersion) -> Void

    @State private var catalog: [AgentVersion] = []
    @State private var openedPackage: String?
    @State private var scrollPosition: String?
    @State private var query = ""
    @State private var listFailure: Error?
    @State private var loading = true
    @State private var working = false
    @State private var feedback = ""
    @State private var operationFailure = ""
    @State private var showOperationFailure = false
    @State private var retry = 0

    private let columns = [GridItem(.adaptive(minimum: 250, maximum: 340), spacing: 18, alignment: .topLeading)]

    private var packages: [HubPackage] {
        Dictionary(grouping: catalog, by: \.name).values
            .compactMap(HubPackage.init)
            .sorted { $0.id.localizedStandardCompare($1.id) == .orderedAscending }
    }

    private var filteredPackages: [HubPackage] {
        let search = query.trimmed
        guard !search.isEmpty else { return packages }
        return packages.filter { package in
            package.id.localizedStandardContains(search) || package.versions.contains {
                $0.description.localizedStandardContains(search) || $0.version.localizedStandardContains(search)
            }
        }
    }

    var body: some View {
        Group {
            if let listFailure {
                RequestState(error: listFailure) { retry += 1 }
            } else if loading && catalog.isEmpty {
                ProgressView("正在读取 Agent 包…")
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else if let package = packages.first(where: { $0.id == openedPackage }) {
                AgentPackageDetailView(api: api, reload: reload, package: package, working: working,
                                       feedback: feedback, close: closePackage, deploy: deploy, export: save)
                    .id(package.id)
            } else {
                browsingPage
            }
        }
        .task(id: LoadKey(api: api, reload: reload, retry: retry)) { await load() }
        .alert("Agent 包操作失败", isPresented: $showOperationFailure) {
            Button("确定", role: .cancel) {}
        } message: {
            Text(operationFailure)
        }
    }

    private var browsingPage: some View {
        Group {
            if catalog.isEmpty {
                OnboardingState(title: "还没有 Agent 包", icon: "shippingbox",
                                message: "导入一个 Agent 源包，开始管理助手版本。",
                                action: "导入 ZIP", retry: openArchive)
            } else if filteredPackages.isEmpty {
                ContentUnavailableView.search(text: query)
            } else {
                shelf
            }
        }
        .searchable(text: $query, placement: .toolbar, prompt: "搜索 Agent 包")
        .toolbar {
            ToolbarItem {
                Button(action: openArchive) { Label("导入 Agent 包", systemImage: "plus") }
                    .disabled(working)
                    .help("导入 Agent 源包 ZIP")
            }
        }
    }

    private var shelf: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 20) {
                HStack(alignment: .firstTextBaseline, spacing: 12) {
                    Text("Agent 包")
                        .font(.system(size: 30, weight: .semibold))
                        .accessibilityAddTraits(.isHeader)
                    Text("\(filteredPackages.count) 个包")
                        .font(.callout.monospacedDigit()).foregroundStyle(.secondary)
                    Spacer(minLength: 0)
                }
                if !feedback.isEmpty { InlineFeedback(message: feedback, symbol: "checkmark.circle") }
                LazyVGrid(columns: columns, alignment: .leading, spacing: 18) {
                    ForEach(filteredPackages) { package in
                        AgentPackageCard(package: package, working: working) {
                            scrollPosition = package.id
                            feedback = ""
                            openedPackage = package.id
                        } export: { archive in
                            save(package.latest, archive)
                        }
                        .id(package.id)
                    }
                }
                .scrollTargetLayout()
            }
            .frame(maxWidth: 1120, alignment: .leading)
            .padding(.horizontal, 34)
            .padding(.vertical, 29)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .scrollPosition(id: $scrollPosition)
        .background(Color.workbenchListBackground)
    }

    private func closePackage() {
        feedback = ""
        openedPackage = nil
    }

    private func load() async {
        loading = true
        defer { loading = false }
        do {
            catalog = try await api.get(["v1", "agents"])
            listFailure = nil
        } catch where !Task.isCancelled {
            listFailure = error
        } catch {}
    }

    private func openArchive() {
        guard !working else { return }
        let panel = NSOpenPanel()
        panel.allowedContentTypes = [.zip]
        panel.canChooseDirectories = false
        panel.allowsMultipleSelection = false
        panel.prompt = "导入"
        panel.begin { result in
            guard result == .OK, let url = panel.url else { return }
            Task { await importArchive(url) }
        }
    }

    private func importArchive(_ url: URL) async {
        working = true
        defer { working = false }
        do {
            let data = try await Task.detached { try Data(contentsOf: url, options: .mappedIfSafe) }.value
            let manifest = try await api.importArchive(data)
            query = ""
            await load()
            scrollPosition = manifest.name
            feedback = "已导入 \(manifest.name) \(manifest.version)"
        } catch {
            report(error)
        }
    }

    private func save(_ version: AgentVersion, _ archive: AgentArchive) {
        guard !working else { return }
        let panel = NSSavePanel()
        panel.allowedContentTypes = [.zip]
        panel.nameFieldStringValue = "\(version.name)-\(version.version)-\(archive.rawValue).zip"
        panel.prompt = "导出"
        panel.begin { result in
            guard result == .OK, let url = panel.url else { return }
            Task {
                working = true
                defer { working = false }
                do {
                    let data = try await api.download(version.path + [archive.rawValue + ".zip"])
                    try data.write(to: url, options: .atomic)
                    feedback = "已导出 \(url.lastPathComponent)"
                } catch {
                    report(error)
                }
            }
        }
    }

    private func report(_ error: Error) {
        operationFailure = error.localizedDescription
        showOperationFailure = true
    }

    private struct LoadKey: Equatable {
        let api: AirCatAPI
        let reload: Int
        let retry: Int
    }
}

struct HubPackage: Identifiable {
    let latest: AgentVersion
    let versions: [AgentVersion]
    var id: String { latest.name }

    init?(_ versions: [AgentVersion]) {
        let sorted = versions.sorted { $0.version.compare($1.version, options: .numeric) == .orderedDescending }
        guard let latest = sorted.first else { return nil }
        self.latest = latest
        self.versions = sorted
    }
}

enum AgentArchive: String, CaseIterable, Identifiable {
    case pi, codex, cursor, source
    var id: Self { self }

    var title: String {
        switch self {
        case .pi: "Pi ZIP"
        case .codex: "Codex ZIP"
        case .cursor: "Cursor ZIP"
        case .source: "源包 ZIP"
        }
    }
}

struct AgentArchiveMenu: View {
    let version: AgentVersion
    let working: Bool
    let export: (AgentArchive) -> Void

    var body: some View {
        Menu {
            ForEach(AgentArchive.allCases) { archive in
                Button(archive.title) { export(archive) }
            }
        } label: {
            Label("获取", systemImage: "arrow.down")
        }
        .disabled(working)
        .accessibilityLabel("获取 \(version.name) \(version.version)")
        .help("导出此版本到 Pi、Codex 或 Cursor")
    }
}
