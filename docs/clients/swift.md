# Swift 参考客户端（iOS 15+ / macOS 12+）

传言中枢的线协议见 [docs/protocol.md](../protocol.md) 第 10 节。下面的实现刻意保持最小：只依赖 `Foundation`，覆盖发布、读取、快照与订阅。生产使用建议再加日志、指标与更细的重连退避。

```swift
import Foundation

struct HubMessage: Decodable, Identifiable {
    let id: String
    let topic: String
    let kind: String?
    let sequenceId: String?
    let title: String?
    let message: String?
    let contentType: String?
    let correlationId: String?
    let time: Int64
    let seq: Int64?

    enum CodingKeys: String, CodingKey {
        case id, topic, kind, title, message, time, seq
        case sequenceId = "sequence_id"
        case contentType = "content_type"
        case correlationId = "correlation_id"
    }
}

struct HubError: Error { let status: Int; let message: String }

final class ChuanyanHub {
    private let baseURL: URL
    private let token: String
    private let session = URLSession(configuration: .default)

    init?(base: String, token: String) {
        guard let url = URL(string: base), url.scheme == "http" || url.scheme == "https" else { return nil }
        self.baseURL = url
        self.token = token
    }

    private func request(_ method: String, _ path: String, body: Data? = nil, lastEventID: String? = nil) -> URLRequest {
        var request = URLRequest(url: baseURL.appendingPathComponent(path))
        request.httpMethod = method
        request.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        if let lastEventID { request.setValue(lastEventID, forHTTPHeaderField: "Last-Event-ID") }
        if body != nil { request.setValue("application/json", forHTTPHeaderField: "Content-Type") }
        request.httpBody = body
        return request
    }

    private func decode<T: Decodable>(_ type: T.Type, _ data: Data) throws -> T {
        struct Envelope<U: Decodable>: Decodable { let data: U }
        return try JSONDecoder().decode(Envelope<T>.self, from: data).data
    }

    /// 写入状态槽位；同 key 后写覆盖。
    func publishState<T: Encodable>(topic: String, key: String, value: T) async throws -> HubMessage {
        struct Payload<T: Encodable>: Encodable { let kind = "state"; let key: String; let payload: T }
        let body = try JSONEncoder().encode(Payload(key: key, payload: value))
        let (data, response) = try await session.data(for: request("POST", "/api/v1/hub/topics/\(topic)/messages", body: body))
        try Self.check(response, data)
        return try decode(HubMessage.self, data)
    }

    /// 发布事件或命令。
    func publish(topic: String, kind: String, title: String? = nil, message: String? = nil,
                 correlationId: String? = nil, idempotencyKey: String? = nil) async throws -> HubMessage {
        struct Payload: Encodable {
            let kind: String; let title: String?; let message: String?
            let correlationId: String?
            enum CodingKeys: String, CodingKey { case kind, title, message; case correlationId = "correlation_id" }
        }
        var request = request("POST", "/api/v1/hub/topics/\(topic)/messages",
                              body: try JSONEncoder().encode(Payload(kind: kind, title: title, message: message, correlationId: correlationId)))
        if let idempotencyKey { request.setValue(idempotencyKey, forHTTPHeaderField: "Idempotency-Key") }
        let (data, response) = try await session.data(for: request)
        try Self.check(response, data)
        return try decode(HubMessage.self, data)
    }

    /// 读取单个状态槽位；不存在返回 nil。
    func state(topic: String, key: String) async throws -> HubMessage? {
        let (data, response) = try await session.data(for: request("GET", "/api/v1/hub/topics/\(topic)/state/\(key)"))
        if (response as? HTTPURLResponse)?.statusCode == 404 { return nil }
        try Self.check(response, data)
        return try decode(HubMessage.self, data)
    }

    /// 主题下所有状态槽位的最新值。
    func states(topic: String) async throws -> [HubMessage] {
        struct Page: Decodable { let states: [HubMessage] }
        let (data, response) = try await session.data(for: request("GET", "/api/v1/hub/topics/\(topic)/state"))
        try Self.check(response, data)
        return try decode(Page.self, data).states
    }

    /// 订阅：默认只听实时；启动时传 since（比如 0 表示从最早回放）。
    /// 断线后带 Last-Event-ID 重连；按 id 去重后交给调用方。
    func subscribe(topic: String, since: Int64? = nil) -> AsyncThrowingStream<HubMessage, Error> {
        AsyncThrowingStream { continuation in
            let task = Task {
                var path = "/api/v1/hub/topics/\(topic)/events"
                if let since { path += "?since=\(since)" }
                var lastEventID: String?
                while !Task.isCancelled {
                    do {
                        let (bytes, response) = try await session.bytes(for: request("GET", path, lastEventID: lastEventID))
                        try Self.check(response, Data())
                        path = "/api/v1/hub/topics/\(topic)/events"
                        var currentID: String?
                        for try await line in bytes.lines {
                            if line.hasPrefix("id: ") { currentID = String(line.dropFirst(4)) }
                            if line.hasPrefix("data: "), let data = String(line.dropFirst(6)).data(using: .utf8) {
                                let message = try? JSONDecoder().decode(HubMessage.self, from: data)
                                // open 事件没有 kind/id，跳过。
                                if let message, message.kind != nil {
                                    lastEventID = message.id
                                    continuation.yield(message)
                                }
                                currentID = nil
                            }
                        }
                    } catch {
                        if Task.isCancelled { break }
                        try? await Task.sleep(for: .seconds(1))
                    }
                }
                continuation.finish()
            }
            continuation.onTermination = { _ in task.cancel() }
        }
    }

    private static func check(_ response: URLResponse, _ data: Data) throws {
        guard let http = response as? HTTPURLResponse else { throw HubError(status: 0, message: "no response") }
        guard (200..<300).contains(http.statusCode) else {
            let text = String(data: data, encoding: .utf8) ?? ""
            throw HubError(status: http.statusCode, message: text)
        }
    }
}
```

要点：

- 令牌用 `Authorization: Bearer`，URL 里不要放 `?token=`。
- `kind=state` 必须带 `key`；同一 `topic+key` 后写覆盖，最新值常驻。
- 订阅默认只推实时；要补历史传 `since`（`0` 表示从最早），重连必须带 `Last-Event-ID`（上面的实现自动维护）。
- 重复消息按 `id` 去重（服务端为至少一次语义）。
- 命令/回执：发布 `kind=command` + `correlation_id`，响应方收到后发布 `kind=result` + 同一个 `correlation_id`。
