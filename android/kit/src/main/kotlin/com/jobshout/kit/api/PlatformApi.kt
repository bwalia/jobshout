package com.jobshout.kit.api

import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.serialization.builtins.ListSerializer

/**
 * The calls the screens make, each mapped to a value or an [ApiError].
 * Screens never see HTTP.
 */
class PlatformApi(private val http: HttpCore) {

    suspend fun me(): User = get(Endpoints.me, User.serializer())

    suspend fun agents(search: String? = null): List<Agent> =
        get(Endpoints.agents, Page.serializer(Agent.serializer()),
            query = page(100) + ("search" to search?.trim()?.ifEmpty { null })).data

    suspend fun agent(id: String): Agent = get(Endpoints.agent, Agent.serializer(), listOf(id))

    /** The launch form: the agent's builtin schema, else the generic one for custom agents. */
    suspend fun launchSchema(agent: Agent): AgentSchema {
        agent.builtin?.let { builtin ->
            val all = runCatching { get(Endpoints.agentSchemas, ListSerializer(AgentSchema.serializer())) }.getOrNull()
            all?.firstOrNull { it.builtin == builtin }?.let { return it }
        }
        return get(Endpoints.genericAgentSchema, AgentSchema.serializer())
    }

    suspend fun projects(): List<Project> =
        get(Endpoints.projects, Page.serializer(Project.serializer()), query = page(100)).data

    suspend fun createProject(name: String): Project =
        send(Endpoints.createProject, Project.serializer(), JobShoutJson.encodeToString(CreateProjectRequest.serializer(), CreateProjectRequest(name)))

    suspend fun launch(agentId: String, projectId: String?, values: Map<String, String>): LaunchResult =
        send(Endpoints.launchTask, LaunchResult.serializer(),
            JobShoutJson.encodeToString(LaunchRequest.serializer(), LaunchRequest(agentId, projectId, values = values)))

    suspend fun tasks(status: String? = null, perPage: Int = 50): List<WorkTask> =
        get(Endpoints.tasks, Page.serializer(WorkTask.serializer()), query = page(perPage) + ("status" to status)).data

    /** Schedules, next run first; ones with no next run (paused, finished) last. */
    suspend fun schedules(): List<Schedule> =
        get(Endpoints.schedules, Page.serializer(Schedule.serializer()), query = page(100)).data
            .sortedWith(compareBy<Schedule> { it.nextRunAt == null }.thenBy { Dates.parse(it.nextRunAt) })

    suspend fun createSchedule(name: String, agentId: String, prompt: String, preset: String): Schedule =
        send(Endpoints.createSchedule, Schedule.serializer(),
            JobShoutJson.encodeToString(ScheduleRequest.serializer(),
                ScheduleRequest(name = name.trim(), agentId = agentId, inputPrompt = prompt.trim(), schedulePreset = preset)))

    /** Pause ("paused") or resume ("active"). Only the status is sent, so nothing else changes. */
    suspend fun setScheduleStatus(id: String, status: String): Schedule =
        send(Endpoints.updateSchedule, Schedule.serializer(),
            JobShoutJson.encodeToString(ScheduleStatusUpdate.serializer(), ScheduleStatusUpdate(status)), listOf(id))

    /** A board task, not started (New task). Lands in Backlog unless [status] says otherwise. */
    suspend fun createTask(projectId: String, title: String, description: String?, agentId: String?, status: String = "backlog"): WorkTask =
        send(Endpoints.createTask, WorkTask.serializer(),
            JobShoutJson.encodeToString(CreateTaskRequest.serializer(),
                CreateTaskRequest(projectId, title.trim(), description?.trim()?.ifEmpty { null }, status, agentId)))

    /** Move a task to another board column. */
    suspend fun transitionTask(id: String, status: String): WorkTask =
        send(Endpoints.transitionTask, WorkTask.serializer(),
            JobShoutJson.encodeToString(TransitionTaskRequest.serializer(), TransitionTaskRequest(status)), listOf(id))

    suspend fun task(id: String): WorkTask = get(Endpoints.task, WorkTask.serializer(), listOf(id))

    suspend fun runs(taskId: String): List<TaskRun> =
        get(Endpoints.taskRuns, Page.serializer(TaskRun.serializer()), listOf(taskId), page(20)).data

    suspend fun knowledge(agentId: String): List<KnowledgeFile> =
        get(Endpoints.agentKnowledge, ListSerializer(KnowledgeFile.serializer()), listOf(agentId))

    suspend fun skills(agentId: String): List<Skill> =
        get(Endpoints.agentSkills, ListSerializer(Skill.serializer()), listOf(agentId))

    suspend fun approvals(status: String? = "pending"): List<Approval> =
        get(Endpoints.approvals, ListSerializer(Approval.serializer()), query = mapOf("status" to status))

    suspend fun approval(id: String): Approval = get(Endpoints.approval, Approval.serializer(), listOf(id))

    /** 202: decided; the paused run resumes on the server in the background. */
    suspend fun decide(approvalId: String, approve: Boolean, reason: String?): Approval =
        send(Endpoints.decideApproval, Approval.serializer(),
            JobShoutJson.encodeToString(DecideRequest.serializer(),
                DecideRequest(if (approve) "approve" else "reject", reason?.trim()?.ifEmpty { null })),
            listOf(approvalId))

    suspend fun startChatSession(agentId: String?): ChatSession =
        send(Endpoints.startChatSession, ChatSession.serializer(),
            JobShoutJson.encodeToString(StartChatSessionRequest.serializer(), StartChatSessionRequest(agentId)))

    /** Newest first. */
    suspend fun chatSessions(perPage: Int = 50): List<ChatSession> =
        get(Endpoints.chatSessions, Page.serializer(ChatSession.serializer()), query = page(perPage)).data
            .sortedByDescending { Dates.parse(it.updatedAt) }

    /** History, oldest first. */
    suspend fun chatMessages(sessionId: String, limit: Int = 100): List<ChatMessage> =
        get(Endpoints.chatMessages, ListSerializer(ChatMessage.serializer()), listOf(sessionId),
            mapOf("limit" to limit.toString()))

    suspend fun deleteChatSession(id: String) {
        wrap { http.call<Unit>(Endpoints.deleteChatSession, null, listOf(id)) }
    }

    suspend fun devices(): List<Device> = get(Endpoints.devices, DeviceList.serializer()).devices

    suspend fun revokeDevice(id: String) {
        wrap { http.call<Unit>(Endpoints.revokeDevice, null, listOf(id)) }
    }

    /** Stores this install's FCM token so the server can notify it; "" turns notifications off. */
    suspend fun setPushToken(deviceId: String, token: String) {
        wrap {
            http.call<Unit>(Endpoints.setDevicePush, null, listOf(deviceId),
                body = JobShoutJson.encodeToString(DevicePushRequest.serializer(), DevicePushRequest(token)))
        }
    }

    /** Whether this person has the internet phone on this server. */
    suspend fun hasPhone(): Boolean = try {
        get(Endpoints.phoneApp, PhoneApp.serializer()).enabled
    } catch (e: ApiError) {
        if (e.status == 403 || e.status == 404) false else throw e
    }

    suspend fun phoneTicket(): String = send(Endpoints.phoneTicket, PhoneTicket.serializer(), "{}").ticket

    suspend fun phonePeople(): List<PhonePerson> = get(Endpoints.phonePeople, ListSerializer(PhonePerson.serializer()))

    suspend fun phoneCalls(): List<PhoneCall> = get(Endpoints.phoneCalls, ListSerializer(PhoneCall.serializer()))

    /** Makes this phone ring for calls while the app is closed, through its FCM token. */
    suspend fun addPhoneDevice(deviceId: String) {
        wrap { http.call<Unit>(Endpoints.addPhoneDevice, null, listOf(deviceId), body = "{}") }
    }

    suspend fun logoutEverywhere() {
        wrap { http.call<Unit>(Endpoints.logoutAll, null) }
    }

    /** Agents by id, for labelling approvals. Failure is fine: rows say "Agent". */
    suspend fun agentNames(): Map<String, String> =
        runCatching { agents().associate { it.id to it.name } }.getOrDefault(emptyMap())

    /** Home: running, in review, recent, agent count. */
    suspend fun homeSummary(): HomeSummary = wrap {
        coroutineScope {
            val running = async { tasks("in_progress", 20) }
            val review = async { tasks("review", 20) }
            val recent = async { tasks(null, 20) }
            val agents = async { agents() }
            HomeSummary(running.await(), review.await(),
                recent.await().sortedByDescending { Dates.parse(it.updatedAt) }, agents.await().size)
        }
    }

    private fun page(perPage: Int) = mapOf<String, String?>("page" to "1", "per_page" to perPage.toString())

    private suspend fun <T> get(
        endpoint: Endpoint,
        s: kotlinx.serialization.KSerializer<T>,
        path: List<String> = emptyList(),
        query: Map<String, String?> = emptyMap(),
    ): T = wrap { http.call(endpoint, s, path, query) ?: throw ApiError(null, "JobShout sent an empty response.") }

    private suspend fun <T> send(
        endpoint: Endpoint,
        s: kotlinx.serialization.KSerializer<T>,
        body: String,
        path: List<String> = emptyList(),
    ): T = wrap { http.call(endpoint, s, path, body = body) ?: throw ApiError(null, "JobShout sent an empty response.") }

    private suspend fun <T> wrap(block: suspend () -> T): T = try {
        block()
    } catch (e: kotlinx.coroutines.CancellationException) {
        throw e
    } catch (e: Throwable) {
        throw ApiError.from(e)
    }
}

data class HomeSummary(
    val running: List<WorkTask>,
    val review: List<WorkTask>,
    val recent: List<WorkTask>,
    val totalAgents: Int,
)
