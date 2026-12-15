import JobShoutAPI

/// What a chat shows from the stored history.
enum ChatTranscript {
    /// Only what was said: user and agent turns. Tool rows are the agent's working
    /// notes (raw tool output wrapped in untrusted-content markers) and system rows
    /// are internal; the web hides both, and so does Android.
    static func visible(_ messages: [ChatMessage]) -> [ChatMessage] {
        messages.filter { $0.role == "user" || $0.role == "agent" }
    }

    /// The server often stores its error as the reply ("That took too long…").
    /// Show the error line only when the transcript doesn't already say it.
    static func errorToShow(_ error: String?, after messages: [ChatMessage]) -> String? {
        guard let error else { return nil }
        let last = messages.last?.content.trimmingCharacters(in: .whitespacesAndNewlines)
        return last == error.trimmingCharacters(in: .whitespacesAndNewlines) ? nil : error
    }
}
