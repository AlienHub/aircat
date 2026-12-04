import Foundation
import SwiftUI

struct ComposeView: View {
    let api: AirCatAPI
    let reload: Int
    let initialPackage: String?

    @State private var packages: [AgentVersion] = []
    @State private var projects: [ComposeProject] = []
    @State private var agents: [ComposeProjectDetail.Project.Agent] = []
    @State private var records: [DeploymentRecord] = []
    @State private var input = DeploymentInput()
    @State private var preview: Preview?
    @State private var result: DeploymentResult?
    @State private var loading = true
    @State private var working = false
    @State private var applied = false
    @State private var failure: Error?
    @State private var feedback = ""
    @State private var agentFailure = ""
    @State private var retry = 0

    private let deploymentPath = ["v1", "compose", "deployments"]
    private var currentPackage: AgentVersion? { packages.first { $0.id == input.packageId } }

    var body: some View {
        Group {
            if loading && failure == nil {
                ProgressView("正在连接 Agent Compose…").frame(maxWidth: .infinity, maxHeight: .infinity)
            } else if let failure {
                RequestState(error: failure, compose: true) { retry += 1 }
            } else {
                DetailPage {
                    DetailSection(title: "部署目标") {
                        options
                    }
                    if let result {
                        Divider()
                        DetailSection(title: applied ? "部署已提交" : "部署预览") {
                            let revision = result.revision ?? result.project?.currentRevision
                            DetailRow(title: result.project?.name ?? "项目", value: revision.map { "r\($0)" } ?? "")
                            ForEach(Array(result.feedback.enumerated()), id: \.offset) { _, line in
                                Text(line).foregroundStyle(.secondary).textSelection(.enabled)
                            }
                            if let message = result.recordError?.nonEmpty {
                                InlineFeedback(message: message, symbol: "exclamationmark.circle")
                            }
                        }
                    }
                    if !feedback.isEmpty { InlineFeedback(message: feedback, symbol: "exclamationmark.circle") }
                    Divider()
                    DetailSection(title: "部署记录") {
                        if records.isEmpty { Text("暂无部署记录。").foregroundStyle(.secondary) }
                        ForEach(records) { record in
                            DetailRow(title: record.project, subtitle: "\(record.name)@\(record.version) · \(record.agent)",
                                      value: "r\(record.revision)", icon: "clock")
                        }
                    }
                }
            }
        }
        .toolbar {
            ToolbarItemGroup {
                Button("预览") { Task { await deploy(shouldApply: false) } }
                    .disabled(!canPreview)
                Button("应用部署") { Task { await deploy(shouldApply: true) } }
                    .buttonStyle(.borderedProminent)
                    .disabled(preview == nil || working)
            }
        }
        .task(id: LoadKey(api: api, reload: reload, retry: retry)) { await load() }
        .task(id: ProjectKey(api: api, name: input.project, reload: reload)) {
            await loadAgents(project: input.project)
        }
        .onChange(of: input) { _, _ in
            if preview?.input != input {
                preview = nil
                if !applied { result = nil }
            }
            feedback = ""
        }
    }

    private var canPreview: Bool {
        !loading && !working && failure == nil && currentPackage != nil
            && (input.existing ? !input.project.isEmpty && !input.agent.isEmpty
                : !input.projectName.trimmed.isEmpty && !input.agentName.trimmed.isEmpty)
    }

    private var options: some View {
        Form {
            Picker("Agent 包版本", selection: $input.packageId) {
                if packages.isEmpty { Text("没有可用的包").tag("") }
                ForEach(packages) { Text($0.id).tag($0.id) }
            }
            Picker("部署方式", selection: $input.existing) {
                Text("新建项目").tag(false)
                Text("更新现有项目").tag(true)
            }
            .pickerStyle(.segmented)
            if input.existing {
                Picker("项目", selection: $input.project) {
                    if projects.isEmpty { Text("没有可用的项目").tag("") }
                    ForEach(projects) { project in
                        Text("\(project.name) · r\(project.currentRevision ?? 0)").tag(project.name)
                    }
                }
                Picker("Agent", selection: $input.agent) {
                    if agents.isEmpty { Text("没有可用的 Agent").tag("") }
                    ForEach(agents) { Text($0.title).tag($0.id) }
                }
                if !agentFailure.isEmpty { InlineFeedback(message: agentFailure, symbol: "exclamationmark.circle") }
            } else {
                TextField("项目名称", text: $input.projectName)
                TextField("Agent 名称", text: $input.agentName)
                TextField("模型", text: $input.model, prompt: Text("Compose 默认模型"))
                TextField("容器镜像", text: $input.image, prompt: Text("Compose 默认镜像"))
                TextField("工作区", text: $input.workspace, prompt: Text("Compose 主机上的绝对路径，可选"))
            }
        }
        .formStyle(.columns)
        .textFieldStyle(.roundedBorder)
        .disabled(working)
        .onChange(of: input.packageId) { old, new in
            let oldName = packages.first { $0.id == old }?.name
            guard let name = packages.first(where: { $0.id == new })?.name else { return }
            if input.projectName.isEmpty || input.projectName == oldName.map({ "\($0)-demo" }) { input.projectName = name + "-demo" }
            if input.agentName.isEmpty || input.agentName == oldName { input.agentName = name }
        }
    }

    private func load() async {
        loading = true
        defer { loading = false }
        failure = nil
        preview = nil
        do {
            async let versions: [AgentVersion] = api.get(["v1", "agents"])
            async let recent: [DeploymentRecord] = api.get(deploymentPath)
            let available: ComposeProjects = try await api.get(["v1", "compose", "projects"])
            let (catalog, history) = try await (versions, recent)
            projects = available.projects ?? []
            packages = catalog
            records = history
            if !packages.contains(where: { $0.id == input.packageId }) {
                let chosen = packages.first { $0.id == initialPackage } ?? packages.first
                input.packageId = chosen?.id ?? ""
                if let name = chosen?.name {
                    if input.projectName.isEmpty { input.projectName = name + "-demo" }
                    if input.agentName.isEmpty { input.agentName = name }
                }
            }
            if !projects.contains(where: { $0.id == input.project }) { input.project = projects.first?.id ?? "" }
        } catch where !Task.isCancelled {
            failure = error
        } catch {}
    }

    private func loadAgents(project: String) async {
        agentFailure = ""
        agents = []
        input.agent = ""
        guard !project.isEmpty else { return }
        do {
            let detail: ComposeProjectDetail = try await api.get(["v1", "compose", "projects", project])
            agents = detail.project?.agents ?? []
            input.agent = agents.first?.id ?? ""
        } catch where !Task.isCancelled {
            agentFailure = error.localizedDescription
        } catch {}
    }

    private func deploy(shouldApply: Bool) async {
        guard !working, let version = currentPackage else { return }
        let submitted = input
        let prior = preview
        if shouldApply && prior?.input != submitted { return }
        working = true
        preview = nil
        result = nil
        applied = false
        feedback = ""
        defer { working = false }
        do {
            let json = try submitted.request(version: version, apply: shouldApply, hash: prior?.hash)
            let response: DeploymentResult = try await api.send(deploymentPath, json: json)
            if !shouldApply && input != submitted { return }
            result = response
            applied = shouldApply
            if shouldApply {
                records = try await api.get(deploymentPath)
                let available: ComposeProjects = try await api.get(["v1", "compose", "projects"])
                projects = available.projects ?? []
                if !projects.contains(where: { $0.id == input.project }) { input.project = projects.first?.id ?? "" }
            } else {
                preview = Preview(input: submitted, hash: response.expectedSpecHash)
            }
        } catch {
            feedback = error.localizedDescription
        }
    }

    private struct LoadKey: Equatable { let api: AirCatAPI; let reload: Int; let retry: Int }
    private struct ProjectKey: Equatable { let api: AirCatAPI; let name: String; let reload: Int }
    private struct Preview { let input: DeploymentInput; let hash: String? }
}

private struct DeploymentInput: Equatable {
    var packageId = ""
    var existing = false
    var project = ""
    var agent = ""
    var projectName = ""
    var agentName = ""
    var model = ""
    var image = ""
    var workspace = ""

    func request(version: AgentVersion, apply: Bool, hash: String?) throws -> [String: Any] {
        var request: [String: Any] = ["name": version.name, "version": version.version, "apply": apply]
        if apply, let hash = hash?.nonEmpty { request["expected_spec_hash"] = hash }
        if existing {
            request["existing_project"] = project
            request["target"] = ["agent": agent, "spec": NSNull()]
            return request
        }

        var spec: [String: Any] = ["name": agentName.trimmed, "provider": "pi"]
        if let model = model.trimmed.nonEmpty { spec["model"] = model }
        if let image = image.trimmed.nonEmpty { spec["image"] = image }

        var target: [String: Any] = ["agent": agentName.trimmed]
        if let path = workspace.trimmed.nonEmpty {
            guard path.hasPrefix("/"), let last = path.split(separator: "/").last else {
                throw AirCatError(status: 400, message: "工作区需要 Compose 主机上的绝对路径。")
            }
            let parent = (path as NSString).deletingLastPathComponent
            spec["workspace"] = ["provider": "file", "path": String(last), "target": "."]
            target["source"] = ["projectDir": parent, "composePath": (parent as NSString).appendingPathComponent(projectName.trimmed + ".yml")]
        }
        target["spec"] = ["name": projectName.trimmed, "agents": [spec]]
        request["create_only"] = true
        request["target"] = target
        return request
    }
}
