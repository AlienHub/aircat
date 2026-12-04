import Combine
import Foundation
import OSLog

struct AirCatSession: Equatable {
    let address: URL
    let isEmbedded: Bool
}

@MainActor
final class LocalService: ObservableObject {
    enum State: Equatable {
        case starting
        case ready(AirCatSession)
        case failed(String)
    }

    @Published private(set) var state: State = .starting
    let supportDirectory: URL
    let address: URL
    private let port: Int
    private let backend: URL?
    private let legacyConfiguration: URL?
    private let healthSession: URLSession
    private let logger = Logger(subsystem: "com.aircat.desktop", category: "service")
    private var process: Process?
    private var environment: [String: String] = [:]
    private var isStarting = false

    var managementToken: String? { environment["AGENTHUB_ADMIN_TOKEN"] }
    var clientToken: String? { environment["AGENTHUB_MCP_TOKEN"] }

    init(
        port: Int = 8787,
        supportDirectory: URL = FileManager.default.homeDirectoryForCurrentUser
            .appendingPathComponent("Library/Application Support/AirCat", isDirectory: true),
        backend: URL? = Bundle.main.bundleURL.appendingPathComponent("Contents/Helpers/aircat"),
        useExistingLaunchAgent: Bool = true
    ) {
        self.supportDirectory = supportDirectory
        self.backend = backend
        self.port = port
        address = URL(string: "http://127.0.0.1:\(port)/")!
        legacyConfiguration = useExistingLaunchAgent ? FileManager.default.homeDirectoryForCurrentUser
            .appendingPathComponent("Library/LaunchAgents/com.aircat.local.plist") : nil
        let config = URLSessionConfiguration.ephemeral
        config.timeoutIntervalForRequest = 1.5
        config.timeoutIntervalForResource = 2
        config.requestCachePolicy = .reloadIgnoringLocalCacheData
        healthSession = URLSession(configuration: config)
    }

    func start() async {
        guard !isStarting else { return }
        isStarting = true
        defer { isStarting = false }
        state = .starting
        do {
            let existingEnvironment = try readLegacyEnvironment()
            if await isAirCatOnline() {
                connectToOnlineService(legacyEnvironment: existingEnvironment)
                logger.info("Connected to the local AirCat service")
                return
            }

            let files = FileManager.default
            let dataDirectory = supportDirectory.appendingPathComponent("data", isDirectory: true)
            try files.createDirectory(at: dataDirectory, withIntermediateDirectories: true)
            environment = try existingEnvironment ?? createOrReadDesktopEnvironment()
            if process?.isRunning != true {
                try launch(dataDirectory: dataDirectory)
            }
            for _ in 0..<44 {
                if await isAirCatOnline() {
                    connectToOnlineService(legacyEnvironment: existingEnvironment)
                    logger.info("Started the bundled AirCat service")
                    return
                }
                if process?.isRunning == false {
                    break
                }
                try await Task.sleep(for: .milliseconds(180))
            }
            stop()
            state = .failed("无法启动 AirCat 本机服务。请检查端口 \(address.port ?? 8787)，或在数据目录查看 desktop-service.log。")
        } catch is CancellationError {
            stop()
        } catch {
            state = .failed(error.localizedDescription)
            logger.error("AirCat service could not start")
        }
    }

    func stop() {
        process?.terminationHandler = nil
        if process?.isRunning == true {
            process?.terminate()
        }
        process = nil
    }

    private func connectToOnlineService(legacyEnvironment: [String: String]?) {
        let embedded = process?.isRunning == true && ownsListener(process!.processIdentifier)
        if !embedded {
            // Reuse credentials only for an AirCat listener whose process we can identify.
            if let legacyEnvironment, let output = commandOutput("/bin/launchctl", ["list", "com.aircat.local"]),
               let pid = output.split(whereSeparator: \.isNewline).lazy
                .compactMap({ line -> Int32? in
                    guard line.contains("\"PID\"") else { return nil }
                    return Int32(line.filter(\.isNumber))
                }).first, ownsListener(pid) {
                environment = legacyEnvironment
            } else {
                environment = [:]
            }
        }
        state = .ready(AirCatSession(address: address, isEmbedded: embedded))
    }

    private func ownsListener(_ pid: Int32) -> Bool {
        commandOutput("/usr/sbin/lsof", ["-n", "-P", "-a", "-p", String(pid), "-iTCP@127.0.0.1:\(port)", "-sTCP:LISTEN", "-t"])?
            .split(whereSeparator: \.isNewline).contains(Substring(String(pid))) == true
    }

    private func commandOutput(_ executable: String, _ arguments: [String]) -> String? {
        let child = Process()
        let pipe = Pipe()
        child.executableURL = URL(fileURLWithPath: executable)
        child.arguments = arguments
        child.standardOutput = pipe
        child.standardError = FileHandle.nullDevice
        do {
            try child.run()
            let data = pipe.fileHandleForReading.readDataToEndOfFile()
            child.waitUntilExit()
            return child.terminationStatus == 0 ? String(data: data, encoding: .utf8) : nil
        } catch {
            return nil
        }
    }

    private func launch(dataDirectory: URL) throws {
        guard let backend, FileManager.default.isExecutableFile(atPath: backend.path) else {
            throw LocalServiceError.missingBackend
        }
        let files = FileManager.default
        let logURL = supportDirectory.appendingPathComponent("desktop-service.log")
        if !files.fileExists(atPath: logURL.path) {
            guard files.createFile(atPath: logURL.path, contents: nil, attributes: [.posixPermissions: 0o600]) else {
                throw CocoaError(.fileWriteUnknown)
            }
        }
        let log = try FileHandle(forWritingTo: logURL)
        defer { try? log.close() }
        try log.seekToEnd()

        let child = Process()
        child.executableURL = backend
        child.arguments = ["serve", "-listen", "127.0.0.1:\(port)", "-data", dataDirectory.path]
        child.environment = ProcessInfo.processInfo.environment.merging(environment) { _, configured in configured }
        child.currentDirectoryURL = supportDirectory
        child.standardOutput = log
        child.standardError = log
        child.terminationHandler = { [weak self] ended in
            let pid = ended.processIdentifier
            Task { @MainActor in
                guard let self, self.process?.processIdentifier == pid else { return }
                if case .ready(let session) = self.state, session.isEmbedded {
                    self.process = nil
                    self.state = .failed("AirCat 本机服务已退出。你可以重新连接，或在数据目录查看 desktop-service.log。")
                }
            }
        }
        try child.run()
        process = child
    }

    private func isAirCatOnline() async -> Bool {
        do {
            let healthURL = address.appendingPathComponent("healthz")
            let (health, response) = try await healthSession.data(from: healthURL)
            guard let http = response as? HTTPURLResponse, http.statusCode == 200, http.url == healthURL,
                  let body = try JSONSerialization.jsonObject(with: health) as? [String: String], body["status"] == "ok" else {
                return false
            }
            let (page, pageResponse) = try await healthSession.data(from: address)
            guard (pageResponse as? HTTPURLResponse)?.statusCode == 200, pageResponse.url == address,
                  let html = String(data: page, encoding: .utf8) else { return false }
            return html.contains("<title>AirCat</title>") && html.contains("id=\"authForm\"") && html.contains("id=\"packageList\"")
        } catch {
            return false
        }
    }

    private var desktopConfiguration: URL {
        supportDirectory.appendingPathComponent("desktop-service.plist")
    }

    private func readLegacyEnvironment() throws -> [String: String]? {
        guard let legacyConfiguration,
              let config = try readPrivatePlist(legacyConfiguration),
              config["Label"] as? String == "com.aircat.local",
              let arguments = config["ProgramArguments"] as? [String],
              let listen = arguments.firstIndex(of: "-listen"), arguments.indices.contains(listen + 1),
              arguments[listen + 1] == "127.0.0.1:\(port)",
              let data = arguments.firstIndex(of: "-data"), arguments.indices.contains(data + 1),
              arguments[data + 1] == supportDirectory.appendingPathComponent("data").path else { return nil }
        return config["EnvironmentVariables"] as? [String: String] ?? [:]
    }

    private func readDesktopEnvironment() throws -> [String: String]? {
        try readPrivatePlist(desktopConfiguration)?["EnvironmentVariables"] as? [String: String]
    }

    private func createOrReadDesktopEnvironment() throws -> [String: String] {
        if let existing = try readDesktopEnvironment() { return existing }
        let configured = ["AGENTHUB_ADMIN_TOKEN": UUID().uuidString + UUID().uuidString,
                          "AGENTHUB_MCP_TOKEN": UUID().uuidString + UUID().uuidString]
        let bytes = try PropertyListSerialization.data(fromPropertyList: ["EnvironmentVariables": configured], format: .xml, options: 0)
        guard !FileManager.default.fileExists(atPath: desktopConfiguration.path),
              FileManager.default.createFile(atPath: desktopConfiguration.path, contents: bytes, attributes: [.posixPermissions: 0o600]) else {
            throw LocalServiceError.privateConfiguration
        }
        return configured
    }

    private func readPrivatePlist(_ file: URL) throws -> [String: Any]? {
        let files = FileManager.default
        guard files.fileExists(atPath: file.path) else { return nil }
        let attributes = try files.attributesOfItem(atPath: file.path)
        guard attributes[.type] as? FileAttributeType == .typeRegular,
              let mode = attributes[.posixPermissions] as? NSNumber, mode.intValue & 0o077 == 0,
              let owner = attributes[.ownerAccountID] as? NSNumber, owner.uint32Value == getuid() else {
            throw LocalServiceError.privateConfiguration
        }
        let value = try PropertyListSerialization.propertyList(from: Data(contentsOf: file), options: [], format: nil)
        guard let config = value as? [String: Any] else { throw LocalServiceError.privateConfiguration }
        return config
    }
}

private enum LocalServiceError: LocalizedError {
    case missingBackend
    case privateConfiguration

    var errorDescription: String? {
        switch self {
        case .missingBackend: "AirCat.app 中缺少本机服务程序。"
        case .privateConfiguration: "无法读取或创建 AirCat 的私有服务配置。请在数据目录检查配置文件及其权限。"
        }
    }
}
