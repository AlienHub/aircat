import Foundation

struct AgentVersion: Decodable, Identifiable, Hashable {
    let name: String
    let version: String
    let description: String
    var id: String { "\(name)@\(version)" }
    var path: [String] { ["v1", "agents", name, version] }
}

struct AgentDefinition: Decodable {
    struct MCP: Decodable {
        struct Server: Decodable {
            let type: String?
            let url: String?
            let connection: String?
            var address: String {
                if let connection = connection?.nonEmpty { return "网关连接 · \(connection)" }
                return url?.nonEmpty ?? type ?? ""
            }
        }
        let mcpServers: [String: Server]
    }

    let manifest: AgentVersion
    let role: String
    let mcp: MCP
    let skills: [String]?
}

struct GatewayState: Decodable {
    let connections: [GatewayConnection]
    let calls: [GatewayCall]?
    let hasClientToken: Bool
    let publicUrl: String
}

struct GatewayConnection: Decodable, Identifiable {
    let id: String
    let url: String
    let tokenEnv: String?
    let enabled: Bool
    let credentialReady: Bool?
    let toolCount: Int?
    let promptCount: Int?
    let resourceCount: Int?
}

struct GatewayCall: Decodable, Identifiable {
    let at: String
    let tool: String
    let outcome: String
    let durationMs: Int
    var id: String { "\(at)-\(tool)" }
}

struct GatewayProbe: Decodable {
    let tools: [String]
    let promptCount: Int
    let resourceCount: Int
    let warnings: [String]?
}

struct ComposeProject: Decodable, Identifiable {
    let name: String
    let currentRevision: UInt64?
    var id: String { name }
}

struct ComposeProjects: Decodable {
    let projects: [ComposeProject]?
}

struct ComposeProjectDetail: Decodable {
    struct Project: Decodable {
        struct Agent: Decodable, Identifiable {
            let agentName: String
            let displayName: String?
            var id: String { agentName }
            var title: String { displayName?.nonEmpty ?? agentName }
        }
        let agents: [Agent]?
    }
    let project: Project?
}

struct DeploymentRecord: Decodable, Identifiable {
    let name: String
    let version: String
    let project: String
    let agent: String
    let revision: UInt64
    let deployedAt: String
    var id: String { "\(project)-\(agent)-\(revision)-\(deployedAt)" }
}

struct DeploymentResult: Decodable {
    struct Change: Decodable {
        let message: String?
        let resourceType: String?
        let name: String?
    }
    struct Issue: Decodable { let message: String?; let path: String? }

    let project: ComposeProject?
    let revision: UInt64?
    let expectedSpecHash: String?
    let changes: [Change]?
    let issues: [Issue]?
    let recordError: String?

    var feedback: [String] {
        (changes ?? []).map { $0.message?.nonEmpty ?? [$0.resourceType, $0.name].compactMap { $0 }.joined(separator: " · ") }
        + (issues ?? []).compactMap { $0.message?.nonEmpty ?? $0.path }
    }
}

struct RunSummary: Decodable, Identifiable {
    let runId: String
    let runShortId: String?
    let agentName: String?
    let status: Int?
    let error: String?
    var id: String { runId }
    var displayID: String { runShortId?.nonEmpty ?? runId }
    var active: Bool { status == 0 || status == 1 || status == 2 }

    var statusName: String {
        switch status {
        case 1: "等待中"
        case 2: "运行中"
        case 3: "成功"
        case 4: "失败"
        case 5: "已取消"
        default: "未知"
        }
    }
}

struct ComposeRuns: Decodable {
    let runs: [RunSummary]?
}

struct ComposeRun: Decodable {
    let run: Result?
    struct Result: Decodable {
        let summary: RunSummary?
        let output: String?
        let resultJson: String?
    }
}

struct StartedRun: Decodable {
    struct Run: Decodable { let runId: String }
    let run: Run
}
