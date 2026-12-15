package com.jobshout.kit.api

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.contentOrNull

// Wire types for server/api/openapi.yaml. Status fields are plain strings, as
// the spec promises, so a new server value can't break decoding. Dates stay
// ISO-8601 strings; parse them with [Dates] where a screen needs them.

@Serializable
data class ErrorBody(val error: String = "")

@Serializable
data class DeviceInfo(
    val id: String? = null,
    val platform: String = "android",
    val name: String = "",
    @SerialName("app_version") val appVersion: String = "",
)

@Serializable
data class LoginRequest(val email: String, val password: String, val device: DeviceInfo? = null)

@Serializable
data class RegisterRequest(
    val email: String,
    val password: String,
    @SerialName("full_name") val fullName: String,
    @SerialName("org_name") val orgName: String,
    val device: DeviceInfo? = null,
)

@Serializable
data class GoogleCompleteRequest(val ticket: String, val device: DeviceInfo? = null)

@Serializable
data class RefreshRequest(@SerialName("refresh_token") val refreshToken: String)

@Serializable
data class EnabledStatus(val enabled: Boolean = false)

@Serializable
data class AuthResponse(
    @SerialName("access_token") val accessToken: String,
    @SerialName("refresh_token") val refreshToken: String,
    val user: User,
    @SerialName("device_id") val deviceId: String? = null,
)

@Serializable
data class User(
    val id: String,
    val email: String = "",
    @SerialName("full_name") val fullName: String = "",
    @SerialName("avatar_url") val avatarUrl: String? = null,
    val role: String = "",
    @SerialName("org_id") val orgId: String? = null,
)

@Serializable
data class Device(
    val id: String,
    val platform: String = "",
    val name: String = "",
    @SerialName("app_version") val appVersion: String = "",
    @SerialName("has_push") val hasPush: Boolean = false,
    @SerialName("push_environment") val pushEnvironment: String? = null,
    @SerialName("created_at") val createdAt: String? = null,
    @SerialName("last_seen_at") val lastSeenAt: String? = null,
)

@Serializable
data class DeviceList(val devices: List<Device> = emptyList())

@Serializable
data class Page<T>(
    val data: List<T> = emptyList(),
    val total: Int = 0,
    val page: Int = 1,
    @SerialName("per_page") val perPage: Int = 0,
    @SerialName("total_pages") val totalPages: Int = 0,
)

@Serializable
data class Agent(
    val id: String,
    val name: String,
    val role: String = "",
    val description: String? = null,
    @SerialName("avatar_url") val avatarUrl: String? = null,
    val status: String = "idle",
    @SerialName("model_name") val modelName: String? = null,
    @SerialName("performance_score") val performanceScore: Double? = null,
    @SerialName("engine_type") val engineType: String = "",
    val metadata: JsonObject? = null,
) {
    /** The specialist marker the platform seeds on builtin agents. */
    val builtin: String?
        get() = (metadata?.get("builtin") as? JsonPrimitive)?.takeIf { it.isString }
            ?.contentOrNull?.trim()?.takeIf { it.isNotEmpty() }
}

@Serializable
data class AgentSchema(
    val builtin: String,
    val label: String? = null,
    val icon: String? = null,
    val hint: String? = null,
    val fields: List<AgentSchemaField> = emptyList(),
    @SerialName("require_any") val requireAny: List<RequireAny>? = null,
) {
    @Serializable
    data class RequireAny(val keys: List<String> = emptyList(), val question: String? = null)
}

@Serializable
data class AgentSchemaField(
    val key: String,
    val label: String,
    val question: String? = null,
    val type: String? = null,
    val required: Boolean = false,
    @SerialName("min_length") val minLength: Int? = null,
    val min: Int? = null,
    val default: String? = null,
    val placeholder: String? = null,
    val help: String? = null,
    val group: String? = null,
    val options: List<Option>? = null,
) {
    @Serializable
    data class Option(val label: String, val value: String)
}

@Serializable
data class Project(
    val id: String,
    val name: String,
    val description: String? = null,
    val status: String = "",
)

@Serializable
data class CreateProjectRequest(val name: String)

@Serializable
data class CreateTaskRequest(
    @SerialName("project_id") val projectId: String,
    val title: String,
    val description: String? = null,
    val status: String? = null,
    @SerialName("assigned_agent_id") val assignedAgentId: String? = null,
)

@Serializable
data class TransitionTaskRequest(val status: String)

@Serializable
data class WorkTask(
    val id: String,
    @SerialName("project_id") val projectId: String = "",
    val title: String,
    val description: String? = null,
    val status: String = "",
    val priority: String = "",
    @SerialName("assigned_agent_id") val assignedAgentId: String? = null,
    @SerialName("created_at") val createdAt: String? = null,
    @SerialName("updated_at") val updatedAt: String? = null,
    @SerialName("completed_at") val completedAt: String? = null,
    @SerialName("last_run_id") val lastRunId: String? = null,
    @SerialName("last_run_status") val lastRunStatus: String? = null,
    @SerialName("last_run_at") val lastRunAt: String? = null,
)

@Serializable
data class TaskRun(
    val id: String,
    @SerialName("task_id") val taskId: String = "",
    @SerialName("agent_id") val agentId: String = "",
    @SerialName("execution_id") val executionId: String? = null,
    val status: String = "",
    @SerialName("pending_approval_id") val pendingApprovalId: String? = null,
    val output: String? = null,
    @SerialName("error_message") val errorMessage: String? = null,
    @SerialName("total_tokens") val totalTokens: Long? = null,
    @SerialName("cost_usd") val costUsd: Double? = null,
    @SerialName("latency_ms") val latencyMs: Long? = null,
)

@Serializable
data class LaunchRequest(
    @SerialName("agent_id") val agentId: String,
    @SerialName("project_id") val projectId: String? = null,
    @SerialName("task_id") val taskId: String? = null,
    val values: Map<String, String> = emptyMap(),
)

@Serializable
data class LaunchResult(
    val kind: String = "",
    val task: WorkTask? = null,
    @SerialName("run_id") val runId: String? = null,
    val message: String? = null,
)

@Serializable
data class Approval(
    val id: String,
    @SerialName("execution_id") val executionId: String = "",
    @SerialName("agent_id") val agentId: String = "",
    @SerialName("tool_name") val toolName: String = "",
    @SerialName("tool_input") val toolInput: JsonObject? = null,
    val status: String = "",
    val reason: String? = null,
    @SerialName("requested_at") val requestedAt: String? = null,
    @SerialName("decided_at") val decidedAt: String? = null,
)

@Serializable
data class DecideRequest(val decision: String, val reason: String? = null)

@Serializable
data class KnowledgeFile(
    val id: String,
    val filename: String = "",
    @SerialName("size_bytes") val sizeBytes: Long = 0,
)

@Serializable
data class Skill(
    val id: String,
    val slug: String = "",
    val name: String = "",
    val description: String? = null,
)

@Serializable
data class StartChatSessionRequest(
    @SerialName("agent_id") val agentId: String? = null,
    val source: String = "android",
)

@Serializable
data class ChatSession(
    val id: String,
    @SerialName("agent_id") val agentId: String? = null,
    val source: String = "",
    val metadata: JsonObject? = null,
    @SerialName("created_at") val createdAt: String? = null,
    @SerialName("updated_at") val updatedAt: String? = null,
) {
    /** The server names a chat after its first message (`metadata.title`); null until then. */
    val title: String?
        get() = (metadata?.get("title") as? JsonPrimitive)?.contentOrNull?.trim()?.ifEmpty { null }
}

@Serializable
data class ChatMessage(
    val id: String,
    @SerialName("session_id") val sessionId: String = "",
    /** user, agent, system or tool. */
    val role: String = "",
    val source: String = "",
    val content: String = "",
    @SerialName("created_at") val createdAt: String? = null,
)

@Serializable
data class SendChatMessageRequest(
    val content: String,
    val source: String = "android",
    @SerialName("confirmation_token") val confirmationToken: String? = null,
    @SerialName("display_content") val displayContent: String? = null,
)

@Serializable
data class Schedule(
    val id: String,
    val name: String,
    val description: String? = null,
    @SerialName("task_type") val taskType: String = "",
    @SerialName("agent_id") val agentId: String? = null,
    @SerialName("input_prompt") val inputPrompt: String = "",
    @SerialName("schedule_type") val scheduleType: String = "",
    @SerialName("cron_expression") val cronExpression: String? = null,
    @SerialName("interval_seconds") val intervalSeconds: Int? = null,
    @SerialName("run_at") val runAt: String? = null,
    @SerialName("schedule_preset") val schedulePreset: String? = null,
    val status: String = "",
    @SerialName("last_run_at") val lastRunAt: String? = null,
    @SerialName("next_run_at") val nextRunAt: String? = null,
    @SerialName("run_count") val runCount: Int = 0,
    @SerialName("max_runs") val maxRuns: Int? = null,
)

/** An agent run on a preset (cron) schedule: what iOS and the web create. */
@Serializable
data class ScheduleRequest(
    val name: String,
    @SerialName("task_type") val taskType: String = "agent",
    @SerialName("agent_id") val agentId: String,
    @SerialName("input_prompt") val inputPrompt: String,
    @SerialName("schedule_preset") val schedulePreset: String,
    @SerialName("schedule_type") val scheduleType: String = "cron",
)

@Serializable
data class ScheduleStatusUpdate(val status: String)

/** `PUT /devices/{id}/push`. Android tokens are FCM's; an empty token clears it. */
@Serializable
data class DevicePushRequest(val token: String, val provider: String = "fcm")
