package com.jobshout.kit.live

import com.jobshout.kit.api.JobShoutJson
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.contentOrNull

/** One WebSocket frame. A hint to refetch, never state; unknown types are kept. */
@Serializable
data class LiveEvent(
    val type: String,
    val payload: JsonObject = JsonObject(emptyMap()),
    val timestamp: String? = null,
) {
    enum class Topic { WORK, APPROVALS, AGENTS, OTHER }

    /** What a screen should refetch when this arrives. */
    val topic: Topic
        get() = when (type) {
            "task.transitioned", "task.assigned", "execution.status_changed" -> Topic.WORK
            "approval.requested", "approval.decided" -> Topic.APPROVALS
            "agent.status_changed" -> Topic.AGENTS
            else -> Topic.OTHER
        }

    fun string(key: String): String? = (payload[key] as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull

    companion object {
        fun decode(text: String): LiveEvent? =
            runCatching { JobShoutJson.decodeFromString(serializer(), text) }.getOrNull()
    }
}
