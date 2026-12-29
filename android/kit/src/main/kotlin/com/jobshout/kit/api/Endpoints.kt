package com.jobshout.kit.api

/**
 * Every operation the app calls, spelled exactly as in server/api/openapi.yaml.
 * `OpenApiContractTest` fails if one isn't in the spec; the Go route-drift
 * test in turn fails if the spec names a route the server doesn't register.
 * Together they stop the app shipping against an endpoint that doesn't exist.
 */
data class Endpoint(val method: String, val path: String, val public: Boolean = false) {
    /** `/agents/{agentID}` + ("abc") → `agents/abc` (relative to the API base). */
    fun resolve(vararg args: String): String {
        var i = 0
        val filled = PARAM.replace(path) { args.getOrNull(i++) ?: error("missing path arg for $path") }
        require(i == args.size) { "too many path args for $path" }
        return filled.removePrefix("/")
    }

    private companion object {
        // Both braces escaped: Android's ICU regex rejects a bare `}` the JVM accepts.
        val PARAM = Regex("\\{[^}]+\\}")
    }
}

object Endpoints {
    // Public: no bearer token, and a 401 means "wrong password", not "expired".
    val login = Endpoint("POST", "/auth/login", public = true)
    val register = Endpoint("POST", "/auth/register", public = true)
    val refresh = Endpoint("POST", "/auth/refresh", public = true)
    val logout = Endpoint("POST", "/auth/logout", public = true)
    val googleStatus = Endpoint("GET", "/auth/google/status", public = true)
    val googleComplete = Endpoint("POST", "/auth/google/complete", public = true)

    val logoutAll = Endpoint("POST", "/auth/logout-all")
    val me = Endpoint("GET", "/auth/me")
    val devices = Endpoint("GET", "/devices")
    val revokeDevice = Endpoint("DELETE", "/devices/{deviceID}")
    val setDevicePush = Endpoint("PUT", "/devices/{deviceID}/push")

    val phoneApp = Endpoint("GET", "/phone/app")
    val phoneTicket = Endpoint("POST", "/phone/ticket")
    val phonePeople = Endpoint("GET", "/phone/people")
    val phoneCalls = Endpoint("GET", "/phone/calls")
    val addPhoneDevice = Endpoint("PUT", "/phone/devices/{deviceID}")

    val agents = Endpoint("GET", "/agents")
    val agent = Endpoint("GET", "/agents/{agentID}")
    val agentKnowledge = Endpoint("GET", "/agents/{agentID}/knowledge")
    val agentSkills = Endpoint("GET", "/agents/{agentID}/skills")
    val agentSchemas = Endpoint("GET", "/agent-schemas")
    val genericAgentSchema = Endpoint("GET", "/agent-schemas/generic")

    val projects = Endpoint("GET", "/projects")
    val createProject = Endpoint("POST", "/projects")
    val schedules = Endpoint("GET", "/scheduled-tasks")
    val createSchedule = Endpoint("POST", "/scheduled-tasks")
    val updateSchedule = Endpoint("PUT", "/scheduled-tasks/{taskID}")
    val tasks = Endpoint("GET", "/tasks")
    val createTask = Endpoint("POST", "/tasks")
    val transitionTask = Endpoint("PATCH", "/tasks/{taskID}/transition")
    val launchTask = Endpoint("POST", "/tasks/launch")
    val task = Endpoint("GET", "/tasks/{taskID}")
    val taskRuns = Endpoint("GET", "/tasks/{taskID}/runs")

    val approvals = Endpoint("GET", "/approvals")
    val approval = Endpoint("GET", "/approvals/{approvalID}")
    val decideApproval = Endpoint("POST", "/approvals/{approvalID}/decide")

    val chatSessions = Endpoint("GET", "/chat/sessions")
    val startChatSession = Endpoint("POST", "/chat/sessions")
    val deleteChatSession = Endpoint("DELETE", "/chat/sessions/{sessionID}")
    val chatMessages = Endpoint("GET", "/chat/sessions/{sessionID}/messages")
    val streamChatMessage = Endpoint("POST", "/chat/sessions/{sessionID}/messages/stream")

    val liveEvents = Endpoint("GET", "/ws")

    val all: List<Endpoint> = listOf(
        login, register, refresh, logout, googleStatus, googleComplete, logoutAll, me,
        devices, revokeDevice, setDevicePush,
        phoneApp, phoneTicket, phonePeople, phoneCalls, addPhoneDevice,
        agents, agent, agentKnowledge, agentSkills, agentSchemas, genericAgentSchema,
        projects, createProject, schedules, createSchedule, updateSchedule, tasks, createTask, transitionTask, launchTask, task, taskRuns,
        approvals, approval, decideApproval,
        chatSessions, startChatSession, deleteChatSession, chatMessages, streamChatMessage,
        liveEvents,
    )
}
