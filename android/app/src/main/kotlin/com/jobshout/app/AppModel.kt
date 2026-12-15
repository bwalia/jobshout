package com.jobshout.app

import com.jobshout.kit.AppEnvironment
import com.jobshout.kit.api.HttpCore
import com.jobshout.kit.api.PlatformApi
import com.jobshout.kit.chat.ChatStreamClient
import com.jobshout.kit.auth.AuthService
import com.jobshout.kit.auth.DeviceDescriptor
import com.jobshout.kit.auth.SessionManager
import com.jobshout.kit.auth.StoredSession
import com.jobshout.kit.auth.TokenStore
import com.jobshout.kit.live.LiveEvent
import com.jobshout.kit.live.LiveEventsClient
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/**
 * App-wide state: who is signed in, the API, and the live-event feed that
 * tells screens when to refetch. Same shape as iOS `AppModel`.
 */
class AppModel(
    val environment: AppEnvironment,
    store: TokenStore,
    device: DeviceDescriptor,
) {
    enum class Phase { LAUNCHING, SIGNED_OUT, SIGNED_IN }

    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
    private val http = HttpCore.defaultClient()
    private val auth = AuthService(HttpCore(environment, null, http), device)
    private val session = SessionManager(store) { auth.refresh(it) }
    val api = PlatformApi(HttpCore(environment, session, http))
    val chatStream = ChatStreamClient(environment, session, http)
    private val live = LiveEventsClient(environment.liveEventsUrl, session, http)
    private var liveJob: Job? = null

    private val _phase = MutableStateFlow(Phase.LAUNCHING)
    val phase: StateFlow<Phase> = _phase.asStateFlow()

    private val _liveState = MutableStateFlow(LiveEventsClient.State.DISCONNECTED)
    val liveState: StateFlow<LiveEventsClient.State> = _liveState.asStateFlow()

    /** Bumped per topic when a live event arrives; screens key their loads on it. */
    private val _revisions = MutableStateFlow<Map<LiveEvent.Topic, Int>>(emptyMap())
    val revisions: StateFlow<Map<LiveEvent.Topic, Int>> = _revisions.asStateFlow()

    private val _pendingApprovals = MutableStateFlow(0)
    val pendingApprovals: StateFlow<Int> = _pendingApprovals.asStateFlow()

    /** Bumped when a notification / link asks to show Approvals. */
    private val _approvalsFocus = MutableStateFlow(0)
    val approvalsFocus: StateFlow<Int> = _approvalsFocus.asStateFlow()

    /** Bumped with a task id when a notification asks to show that task. */
    private val _taskFocus = MutableStateFlow<Pair<Int, String>?>(null)
    val taskFocus: StateFlow<Pair<Int, String>?> = _taskFocus.asStateFlow()

    val deviceId: String? get() = session.current?.deviceId

    /** Fetches this install's push token; null when the build has no push. Set by the Application. */
    var pushToken: (suspend () -> String?)? = null

    fun start() {
        session.onSessionEnded { scope.launch { didEndSession() } }
        // Reading the Keystore can block: do it off the main thread.
        scope.launch {
            val current = withContext(Dispatchers.IO) { session.current }
            if (current != null) adopt(current) else _phase.value = Phase.SIGNED_OUT
        }
    }

    // Sign-in

    suspend fun signIn(email: String, password: String) =
        begin(auth.login(email, password, deviceId))

    suspend fun register(email: String, password: String, fullName: String, orgName: String) =
        begin(auth.register(email, password, fullName, orgName, deviceId))

    suspend fun googleEnabled(): Boolean = try {
        auth.googleEnabled()
    } catch (e: Exception) {
        if (e is kotlinx.coroutines.CancellationException) throw e
        android.util.Log.w("JobShout", "google status failed: ${e.javaClass.simpleName}: ${e.message}")
        false
    }

    suspend fun signInWithGoogle(ticket: String) = begin(auth.completeGoogle(ticket, deviceId))

    /** Revokes this device on the server (best-effort) and forgets it locally. */
    suspend fun signOut() {
        session.current?.let { auth.logout(it.refreshToken) }
        session.end()
        didEndSession()
    }

    suspend fun signOutEverywhere() {
        api.logoutEverywhere()
        session.end()
        didEndSession()
    }

    // Lifecycle

    /**
     * Back in the foreground: refetch everything (frames sent while we were
     * stopped are gone) and restart the socket in case the OS killed it.
     */
    fun noteBecameActive() {
        if (_phase.value != Phase.SIGNED_IN) return
        bumpAll()
        scope.launch { refreshApprovalCount() }
        startLive()
    }

    fun noteWentToBackground() {
        liveJob?.cancel()
        liveJob = null
        _liveState.value = LiveEventsClient.State.DISCONNECTED
    }

    fun openApprovals() {
        _approvalsFocus.update { it + 1 }
        bump(LiveEvent.Topic.APPROVALS)
        scope.launch { refreshApprovalCount() }
    }

    fun openTask(id: String) {
        _taskFocus.update { (it?.first ?: 0) + 1 to id }
        bump(LiveEvent.Topic.WORK)
    }

    // Push

    /** Firebase rotated the token: store the new one if someone is signed in. */
    fun pushTokenChanged(token: String) {
        scope.launch { if (_phase.value == Phase.SIGNED_IN) uploadPushToken(token) }
    }

    /** A notification arrived (any thread): refresh what it is about. */
    fun notified(kind: String) {
        scope.launch {
            if (kind == "approval") {
                bump(LiveEvent.Topic.APPROVALS)
                refreshApprovalCount()
            } else bump(LiveEvent.Topic.WORK)
        }
    }

    private suspend fun registerPush() {
        val token = runCatching { pushToken?.invoke() }.getOrNull() ?: return
        uploadPushToken(token)
    }

    private suspend fun uploadPushToken(token: String) {
        val id = deviceId ?: return
        runCatching { api.setPushToken(id, token) }
            .onFailure { android.util.Log.w("JobShout", "push token upload failed: ${it.message}") }
    }

    suspend fun refreshApprovalCount() {
        runCatching { api.approvals("pending") }.onSuccess { _pendingApprovals.value = it.size }
    }

    // Internals

    private suspend fun begin(s: StoredSession) {
        withContext(Dispatchers.IO) { session.begin(s) }
        adopt(s)
    }

    private fun adopt(@Suppress("UNUSED_PARAMETER") s: StoredSession) {
        _phase.value = Phase.SIGNED_IN
        startLive()
        scope.launch { refreshApprovalCount() }
        scope.launch { registerPush() }
    }

    private fun didEndSession() {
        liveJob?.cancel()
        liveJob = null
        _liveState.value = LiveEventsClient.State.DISCONNECTED
        _pendingApprovals.value = 0
        _phase.value = Phase.SIGNED_OUT
    }

    private fun startLive() {
        liveJob?.cancel()
        liveJob = scope.launch {
            live.updates().collect { u ->
                // Events sent while disconnected are gone; refetch once back.
                if (u.state == LiveEventsClient.State.CONNECTED && _liveState.value != LiveEventsClient.State.CONNECTED) bumpAll()
                _liveState.value = u.state
                u.event?.let { e ->
                    bump(e.topic)
                    if (e.topic == LiveEvent.Topic.APPROVALS) refreshApprovalCount()
                }
            }
        }
    }

    private fun bump(topic: LiveEvent.Topic) = _revisions.update { it + (topic to (it[topic] ?: 0) + 1) }

    private fun bumpAll() = listOf(LiveEvent.Topic.WORK, LiveEvent.Topic.APPROVALS, LiveEvent.Topic.AGENTS).forEach(::bump)
}
