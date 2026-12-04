import Foundation

@MainActor
struct AirCatAPI: Equatable {
    let base: URL
    let token: String?

    private static let session = URLSession(configuration: {
        let config = URLSessionConfiguration.ephemeral
        config.timeoutIntervalForRequest = 35
        config.requestCachePolicy = .reloadIgnoringLocalCacheData
        return config
    }(), delegate: LocalOnlyDelegate(), delegateQueue: nil)

    func get<T: Decodable>(_ path: [String]) async throws -> T {
        try await decode(request(path))
    }

    func send<T: Decodable>(_ path: [String], method: String = "POST", json: [String: Any]) async throws -> T {
        try await decode(request(path, method: method, body: JSONSerialization.data(withJSONObject: json)))
    }

    func importArchive(_ data: Data) async throws -> AgentVersion {
        try await decode(request(["v1", "agents", "archive"], method: "POST", body: data, type: "application/zip"))
    }

    func download(_ path: [String]) async throws -> Data {
        try await response(request(path))
    }

    private func request(_ path: [String], method: String = "GET", body: Data? = nil, type: String = "application/json") -> URLRequest {
        var url = base
        for component in path { url.append(component: component) }
        var request = URLRequest(url: url)
        request.httpMethod = method
        if let token, !token.isEmpty {
            request.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        }
        if let body {
            request.setValue(type, forHTTPHeaderField: "Content-Type")
            request.httpBody = body
        }
        return request
    }

    private func decode<T: Decodable>(_ request: URLRequest) async throws -> T {
        let data = try await response(request)
        let decoder = JSONDecoder()
        decoder.keyDecodingStrategy = .convertFromSnakeCase
        return try decoder.decode(T.self, from: data)
    }

    private func response(_ request: URLRequest) async throws -> Data {
        let (data, response) = try await Self.session.data(for: request)
        try Task.checkCancellation()
        guard let http = response as? HTTPURLResponse else { throw URLError(.badServerResponse) }
        guard (200..<300).contains(http.statusCode) else {
            let body = try? JSONDecoder().decode(ErrorBody.self, from: data)
            let issues = body?.issues?.compactMap { $0.message ?? $0.path }.joined(separator: "\n")
            throw AirCatError(status: http.statusCode, message: body?.error ?? issues?.nonEmpty
                ?? "请求失败（HTTP \(http.statusCode)）")
        }
        return data
    }

    private struct ErrorBody: Decodable {
        struct Issue: Decodable { let message: String?; let path: String? }
        let error: String?
        let issues: [Issue]?
    }

    private final class LocalOnlyDelegate: NSObject, URLSessionTaskDelegate {
        func urlSession(_ session: URLSession, task: URLSessionTask, willPerformHTTPRedirection response: HTTPURLResponse,
                        newRequest request: URLRequest) async -> URLRequest? {
            nil
        }
    }
}

struct AirCatError: LocalizedError {
    let status: Int
    let message: String
    var errorDescription: String? { message }
}

extension String {
    var trimmed: String { trimmingCharacters(in: .whitespacesAndNewlines) }
    var nonEmpty: String? { isEmpty ? nil : self }
}
