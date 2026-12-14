package com.jobshout.kit.auth

import com.jobshout.kit.api.AccessTokenProvider
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.serialization.Serializable

/** What survives an app restart. Lives only in [TokenStore] (Keystore-encrypted on device). */
@Serializable
data class StoredSession(
    val accessToken: String,
    val refreshToken: String,
    val deviceId: String?,
    val userId: String,
)

interface TokenStore {
    fun load(): StoredSession?
    fun save(session: StoredSession)
    fun clear()
}

sealed interface RefreshOutcome {
    data class Renewed(val session: StoredSession) : RefreshOutcome
    /** The server refused the refresh token: the session is over. */
    data object Rejected : RefreshOutcome
}

/**
 * Owns the tokens. Every request asks it for the access token; a 401 asks it
 * to renew, and concurrent 401s share one refresh (refresh tokens rotate, so
 * two parallel refreshes would revoke each other).
 */
class SessionManager(
    private val store: TokenStore,
    private val refresher: suspend (refreshToken: String) -> RefreshOutcome,
) : AccessTokenProvider {
    private val lock = Mutex()
    @Volatile private var session: StoredSession? = runCatching { store.load() }.getOrNull()
    private var inFlight: CompletableDeferred<Boolean>? = null
    private val endedHandlers = mutableListOf<() -> Unit>()

    val current: StoredSession? get() = session

    /** Called when the session ends without the user asking (refresh rejected). */
    fun onSessionEnded(handler: () -> Unit) {
        endedHandlers += handler
    }

    fun begin(newSession: StoredSession) {
        store.save(newSession)
        session = newSession
    }

    /** Clears local state. Revoking on the server is the caller's job. */
    fun end() {
        inFlight?.complete(false)
        inFlight = null
        session = null
        runCatching { store.clear() }
    }

    override suspend fun currentAccessToken(): String? = session?.accessToken

    override suspend fun renewAccessToken(failedToken: String?): Boolean {
        val (deferred, owner) = lock.withLock {
            val current = session ?: return false
            // Someone already renewed since this request was sent.
            if (failedToken != null && current.accessToken != failedToken) return true
            inFlight?.let { return@withLock it to null }
            val d = CompletableDeferred<Boolean>()
            inFlight = d
            d to current.refreshToken
        }
        if (owner != null) {
            val ok = performRefresh(owner)
            lock.withLock { if (inFlight === deferred) inFlight = null }
            deferred.complete(ok)
        }
        return deferred.await()
    }

    private suspend fun performRefresh(refreshToken: String): Boolean = try {
        when (val outcome = refresher(refreshToken)) {
            is RefreshOutcome.Renewed -> {
                // Signed out while the refresh was in flight: don't resurrect.
                if (session?.refreshToken != refreshToken) false else {
                    begin(outcome.session); true
                }
            }
            RefreshOutcome.Rejected -> {
                end()
                endedHandlers.forEach { it() }
                false
            }
        }
    } catch (e: Exception) {
        if (e is kotlinx.coroutines.CancellationException) throw e
        // Offline or a server error: keep the session; a later retry may work.
        false
    }
}
