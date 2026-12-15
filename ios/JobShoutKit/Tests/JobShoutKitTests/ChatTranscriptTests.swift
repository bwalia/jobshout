import Foundation
import JobShoutAPI
@testable import JobShoutFeatures
import Testing

@Suite struct ChatTranscriptTests {
    func message(_ role: String, _ content: String) -> ChatMessage {
        ChatMessage(id: UUID().uuidString, sessionId: "s", orgId: "o", role: role, source: "ios", content: content, createdAt: Date())
    }

    @Test func showsOnlyUserAndAgentTurns() {
        let history = [
            message("user", "How many agents do I have?"),
            message("tool", "BEGIN_UNTRUSTED_TOOL_RESULT {\"agents\":[…]} END_UNTRUSTED_TOOL_RESULT"),
            message("system", "internal"),
            message("agent", "You have 31 agents."),
        ]
        #expect(ChatTranscript.visible(history).map(\.role) == ["user", "agent"])
    }

    @Test func dropsAnErrorTheReplyAlreadySays() {
        let history = [message("user", "hi"), message("agent", "That took too long and was stopped.")]
        #expect(ChatTranscript.errorToShow("That took too long and was stopped. ", after: history) == nil)
        #expect(ChatTranscript.errorToShow("Chat failed", after: history) == "Chat failed")
        #expect(ChatTranscript.errorToShow(nil, after: history) == nil)
    }
}
