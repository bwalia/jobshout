package com.jobshout.kit.domain

import com.jobshout.kit.api.JobShoutJson
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonObject

/** One vocabulary for every status string (tasks, runs, approvals, agents). */
enum class StatusTone { RUNNING, WAITING, REVIEW, SUCCESS, FAILURE, NEUTRAL }

data class StatusStyle(val label: String, val tone: StatusTone) {
    companion object {
        fun of(raw: String): StatusStyle = when (raw) {
            "running", "in_progress" -> StatusStyle("Running", StatusTone.RUNNING)
            "active" -> StatusStyle("Active", StatusTone.RUNNING)
            "pending", "awaiting_approval" -> StatusStyle("Awaiting approval", StatusTone.WAITING)
            "queued" -> StatusStyle("Queued", StatusTone.WAITING)
            "todo" -> StatusStyle("To do", StatusTone.WAITING)
            "backlog" -> StatusStyle("Backlog", StatusTone.WAITING)
            "paused" -> StatusStyle("Paused", StatusTone.WAITING)
            "review" -> StatusStyle("In review", StatusTone.REVIEW)
            "approved" -> StatusStyle("Approved", StatusTone.SUCCESS)
            "completed", "done" -> StatusStyle("Completed", StatusTone.SUCCESS)
            "rejected" -> StatusStyle("Rejected", StatusTone.FAILURE)
            "failed" -> StatusStyle("Failed", StatusTone.FAILURE)
            "cancelled" -> StatusStyle("Cancelled", StatusTone.NEUTRAL)
            "idle" -> StatusStyle("Idle", StatusTone.NEUTRAL)
            "offline" -> StatusStyle("Offline", StatusTone.NEUTRAL)
            else -> StatusStyle(
                raw.replace('_', ' ').split(' ').joinToString(" ") { w -> w.replaceFirstChar { it.uppercase() } },
                StatusTone.NEUTRAL,
            )
        }

        /** Statuses where the work is still moving and worth polling. */
        fun isInFlight(raw: String?) = raw in setOf("running", "queued", "in_progress", "pending", "awaiting_approval")
    }
}

object ToolName {
    /** "k8s_apply_manifest" → "K8s apply manifest". */
    fun display(raw: String): String =
        raw.replace('_', ' ').replace('.', ' ').replaceFirstChar { it.uppercase() }
}

object ToolInput {
    private val pretty = Json(JobShoutJson) { prettyPrint = true }

    fun pretty(input: JsonObject?): String? {
        if (input == null || input.isEmpty()) return null
        return pretty.encodeToString(JsonObject.serializer(), JsonObject(input.toSortedMap()))
    }
}

/**
 * Builtins that register a specialist Workspace tab on web (`AGENT_CLIENTS` in
 * `web/nextjs/lib/agents/tab-clients.tsx`). The app never clones those UIs; it
 * opens `/panel/agents/{id}?tab=workspace`. Same list as iOS
 * `AgentWebWorkspace.swift`; `AgentWebWorkspaceTest` keeps the two in sync.
 */
object AgentWebWorkspace {
    val builtins: Set<String> = setOf(
        "career_ops", "mail", "pentester", "pr_reviewer", "credit_controller",
        "simpro_payments", "waf_lab", "seo_analyst", "secrets_rotation", "linux_patch",
        "ab_testing", "article_writer", "images", "course_generator", "jobshout_com_writer",
        "linkedin_poster", "video_producer", "marketing_email_writer", "meta_lead_analyst",
    )

    fun hasWebClient(builtin: String?) = !builtin.isNullOrBlank() && builtin in builtins
}
