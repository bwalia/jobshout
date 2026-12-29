import Foundation
import JobShoutCore

/// A line to the server: `GET /phone-line?ticket=…`.
public final class PhoneLine: CallSocket {
    private let task: URLSessionWebSocketTask
    public let messages: AsyncThrowingStream<String, Error>

    public init(url: URL, session: URLSession = .shared) {
        let task = session.webSocketTask(with: url)
        self.task = task
        messages = AsyncThrowingStream { out in
            let reader = Task {
                do {
                    while true {
                        switch try await task.receive() {
                        case .string(let s): out.yield(s)
                        case .data(let d): out.yield(String(decoding: d, as: UTF8.self))
                        @unknown default: break
                        }
                    }
                } catch { out.finish(throwing: error) }
            }
            out.onTermination = { _ in reader.cancel() }
        }
        task.resume()
    }

    public func opened() async throws {
        try await withCheckedThrowingContinuation { (c: CheckedContinuation<Void, Error>) in
            task.sendPing { error in
                if let error { c.resume(throwing: error) } else { c.resume() }
            }
        }
    }

    public func send(_ text: String) {
        task.send(.string(text)) { error in
            if let error { Log.calls.debug("send: \(error.localizedDescription, privacy: .public)") }
        }
    }

    public func close(goodbye: Bool) {
        // 4000 is not a goodbye to the server, which then keeps an answered call.
        task.cancel(with: goodbye ? .normalClosure : URLSessionWebSocketTask.CloseCode(rawValue: 4000) ?? .abnormalClosure, reason: nil)
    }
}
