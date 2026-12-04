import SwiftUI

struct RunsView: View {
    let api: AirCatAPI
    let reload: Int

    @State private var projects: [ComposeProject] = []
    @State private var project = ""
    @State private var runs: [RunSummary] = []
    @State private var selected: String?
    @State private var response: ComposeRun.Result?
    @State private var loading = true
    @State private var loadingRuns = false
    @State private var projectError: Error?
    @State private var runError: Error?
    @State private var detailError: Error?
    @State private var adding = false
    @State private var retry = 0
    @State private var retryRuns = 0
    @State private var retryDetail = 0

    private var projectPath: [String] { ["v1", "compose", "projects", project] }

    var body: some View {
        Group {
            if let projectError {
                RequestState(error: projectError, compose: true) { retry += 1 }
            } else if loading {
                ProgressView("正在连接 Agent Compose…").frame(maxWidth: .infinity, maxHeight: .infinity)
            } else if projects.isEmpty {
                OnboardingState(title: "暂无 Compose 项目", icon: "square.stack.3d.up",
                                message: "创建 Compose 项目后，可以从这里启动 Agent 并查看运行结果。")
            } else {
                HSplitView {
                    VStack(spacing: 0) {
                        Picker("项目", selection: $project) {
                            ForEach(projects) { Text($0.name).tag($0.name) }
                        }
                        .padding(.horizontal, 12).padding(.vertical, 11)
                        Divider()
                        if let runError {
                            RequestState(error: runError) { retryRuns += 1 }
                        } else {
                            ListCaption(title: "最近运行", count: runs.count)
                            Divider()
                            if loadingRuns && runs.isEmpty {
                                ProgressView().controlSize(.small).frame(maxWidth: .infinity, maxHeight: .infinity)
                            } else {
                                List(runs, selection: $selected) { run in
                                    VStack(alignment: .leading, spacing: 4) {
                                        Text(run.agentName?.nonEmpty ?? run.displayID).font(.callout.weight(.medium))
                                        Text("\(run.displayID) · \(run.statusName)")
                                            .font(.caption).foregroundStyle(.secondary).lineLimit(1)
                                    }
                                    .padding(.vertical, 5)
                                    .tag(run.id)
                                }
                                .listStyle(.plain)
                                .scrollContentBackground(.hidden)
                            }
                        }
                    }
                    .frame(minWidth: 190, idealWidth: 230, maxWidth: 275)
                    .background(Color.workbenchListBackground)
                    runDetail.frame(minWidth: 370, maxWidth: .infinity, maxHeight: .infinity)
                }
            }
        }
        .toolbar {
            ToolbarItem {
                Button { adding = true } label: { Label("新建运行", systemImage: "play") }
                    .disabled(project.isEmpty || projectError != nil)
            }
        }
        .task(id: LoadKey(api: api, reload: reload, retry: retry)) { await loadProjects() }
        .task(id: RunsKey(api: api, project: project, reload: reload, retry: retryRuns)) {
            await loadRuns(at: projectPath, reset: true)
        }
        .task(id: RunKey(api: api, project: project, id: selected, reload: reload, retry: retryDetail)) {
            await followRun(id: selected, at: projectPath)
        }
        .sheet(isPresented: $adding) {
            StartRunSheet(api: api, project: project, path: projectPath) { id in
                await loadRuns(at: projectPath, preferred: id)
            }
        }
    }

    @ViewBuilder private var runDetail: some View {
        if let detailError {
            RequestState(error: detailError) { retryDetail += 1 }
        } else if let response, let summary = response.summary, summary.id == selected {
            DetailPage {
                DetailHeading(title: summary.agentName?.nonEmpty ?? summary.displayID,
                              subtitle: "\(summary.displayID) · \(summary.statusName)", icon: "clock.arrow.circlepath")
                Divider()
                DetailSection(title: "运行输出") {
                    if let text = response.output?.nonEmpty ?? response.resultJson?.nonEmpty ?? summary.error?.nonEmpty {
                        Text(text).font(.system(.callout, design: .monospaced)).textSelection(.enabled)
                    } else if summary.active {
                        ProgressView("正在等待运行结果…").controlSize(.small)
                    } else {
                        Text("没有返回内容。").foregroundStyle(.secondary)
                    }
                }
            }
        } else if selected != nil {
            ProgressView("正在读取运行结果…")
        } else {
            OnboardingState(title: "暂无运行记录", icon: "clock.arrow.circlepath",
                            message: "选择一个 Agent 发起运行。",
                            action: "新建运行", retry: project.isEmpty ? nil : { adding = true })
        }
    }

    private func loadProjects() async {
        loading = true
        defer { loading = false }
        projectError = nil
        do {
            let value: ComposeProjects = try await api.get(["v1", "compose", "projects"])
            projects = value.projects ?? []
            if !projects.contains(where: { $0.name == project }) { project = projects.first?.name ?? "" }
        } catch where !Task.isCancelled {
            projectError = error
        } catch {}
    }

    private func loadRuns(at path: [String], preferred: String? = nil, reset: Bool = false) async {
        runError = nil
        if reset {
            selected = nil
            runs = []
        }
        guard path.last?.isEmpty == false else { return }
        loadingRuns = true
        defer { loadingRuns = false }
        do {
            let value: ComposeRuns = try await api.get(path + ["runs"])
            guard path == projectPath else { return }
            runs = value.runs ?? []
            selected = preferred ?? runs.first { $0.id == selected }?.id ?? runs.first?.id
        } catch where !Task.isCancelled {
            if path == projectPath { runError = error }
        } catch {}
    }

    private func followRun(id: String?, at path: [String]) async {
        response = nil
        detailError = nil
        guard let id, path.last?.isEmpty == false else { return }
        do {
            repeat {
                let result: ComposeRun = try await api.get(path + ["runs", id])
                guard selected == id, path == projectPath else { return }
                guard let run = result.run, let summary = run.summary else {
                    throw AirCatError(status: 404, message: "运行结果缺少状态信息。")
                }
                response = run
                if !summary.active {
                    await loadRuns(at: path, preferred: id)
                    return
                }
                try await Task.sleep(for: .milliseconds(1700))
            } while !Task.isCancelled
        } catch where !Task.isCancelled {
            if selected == id, path == projectPath { detailError = error }
        } catch {}
    }

    private struct LoadKey: Equatable { let api: AirCatAPI; let reload: Int; let retry: Int }
    private struct RunsKey: Equatable { let api: AirCatAPI; let project: String; let reload: Int; let retry: Int }
    private struct RunKey: Equatable { let api: AirCatAPI; let project: String; let id: String?; let reload: Int; let retry: Int }
}

private struct StartRunSheet: View {
    let api: AirCatAPI
    let project: String
    let path: [String]
    let started: (String) async -> Void

    @Environment(\.dismiss) private var dismiss
    @State private var agents: [ComposeProjectDetail.Project.Agent] = []
    @State private var agent = ""
    @State private var prompt = ""
    @State private var working = false
    @State private var error = ""
    @State private var requestId = UUID()

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("新建运行").font(.headline)
            LabeledContent("项目", value: project)
            Picker("Agent", selection: $agent) {
                if agents.isEmpty { Text("没有可用的 Agent").tag("") }
                ForEach(agents) { Text($0.title).tag($0.id) }
            }
            Text("任务").font(.subheadline.weight(.medium))
            TextEditor(text: $prompt)
                .font(.body)
                .frame(height: 108)
                .border(.quaternary)
                .accessibilityLabel("任务")
                .disabled(working)
            if !error.isEmpty { InlineFeedback(message: error, symbol: "exclamationmark.circle") }
            HStack {
                if working { ProgressView().controlSize(.small) }
                Spacer()
                Button("取消") { dismiss() }.keyboardShortcut(.cancelAction).disabled(working)
                Button("开始运行") { Task { await run() } }
                    .keyboardShortcut(.defaultAction)
                    .disabled(agent.isEmpty || prompt.trimmed.isEmpty || working)
            }
        }
        .padding(24).frame(width: 470)
        .task {
            do {
                let detail: ComposeProjectDetail = try await api.get(path)
                agents = detail.project?.agents ?? []
                agent = agents.first?.id ?? ""
            } catch where !Task.isCancelled {
                self.error = error.localizedDescription
            } catch {}
        }
        .onChange(of: prompt) { _, _ in requestId = UUID() }
        .onChange(of: agent) { _, _ in requestId = UUID() }
    }

    private func run() async {
        guard !working else { return }
        working = true
        defer { working = false }
        error = ""
        do {
            let result: StartedRun = try await api.send(path + ["runs"],
                json: ["agent": agent, "prompt": prompt.trimmed, "client_request_id": requestId.uuidString])
            await started(result.run.runId)
            dismiss()
        } catch {
            self.error = error.localizedDescription
        }
    }
}
