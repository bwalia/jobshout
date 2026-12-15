package com.jobshout.kit.chat

/**
 * What the chat screen shows while one turn streams: the reply so far, a status
 * line ("Using task_create…"), and a pending confirmation or clarify question.
 * Same rules as iOS `ChatSessionView.apply(_:)`, kept here so they're tested.
 */
data class ChatTurn(
    val streaming: String = "",
    val status: String? = null,
    val confirmation: ChatStreamEvent? = null,
    val clarify: ChatStreamEvent? = null,
    val error: String? = null,
) {
    /** The in-progress bubble's text, or null when there's nothing to show. */
    val bubble: String?
        get() = streaming.ifEmpty { status }

    fun apply(e: ChatStreamEvent): ChatTurn = when (e.type) {
        "token" -> copy(streaming = streaming + (e.token ?: ""), status = null)
        "tool_call" -> copy(status = e.label ?: e.tool?.let { "Using $it…" } ?: "Working…")
        "tool_result" -> copy(status = e.label ?: "Done with tool")
        "model" -> if (e.model != null) copy(status = e.model) else this
        "confirmation" -> copy(confirmation = e, status = null)
        "clarify" -> copy(clarify = e, status = null)
        "error" -> copy(error = e.error ?: "Chat failed", status = null)
        "done" -> copy(streaming = streaming.ifEmpty { e.doneMessage ?: "" }, status = null)
        else -> this
    }

    companion object {
        /** A turn that has just been sent and has no events yet. */
        val sending = ChatTurn(status = "Thinking…")
    }
}
