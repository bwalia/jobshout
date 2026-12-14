package com.jobshout.kit.live

import com.jobshout.kit.api.AccessTokenProvider
import kotlinx.coroutines.channels.awaitClose
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.callbackFlow
import kotlinx.coroutines.flow.channelFlow
import kotlinx.coroutines.isActive
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import kotlin.math.min
import kotlin.math.pow
import kotlin.random.Random

/**
 * Keeps one authenticated WebSocket open while collected and reconnects with
 * capped exponential backoff. Connection state is exposed so the UI never
 * presents stale data as live. OkHttp's ping interval is the keepalive.
 */
class LiveEventsClient(
    private val url: String,
    private val tokens: AccessTokenProvider,
    private val client: OkHttpClient,
) {
    enum class State { CONNECTING, CONNECTED, DISCONNECTED }

    data class Update(val event: LiveEvent?, val state: State)

    fun updates(): Flow<Update> = channelFlow {
        var attempt = 0
        while (isActive) {
            send(Update(null, State.CONNECTING))
            var connected = false
            connection().collect { u ->
                if (u.state == State.CONNECTED) connected = true
                send(u)
            }
            send(Update(null, State.DISCONNECTED))
            // The upgrade was refused with 401: renew before the next attempt.
            rejectedToken?.let { rejectedToken = null; tokens.renewAccessToken(it) }
            attempt = if (connected) 0 else attempt + 1
            delay(backoffMillis(attempt))
        }
    }

    private fun connection(): Flow<Update> = callbackFlow {
        val token = tokens.currentAccessToken()
        if (token == null) {
            close(); return@callbackFlow
        }
        val request = Request.Builder().url(url).header("Authorization", "Bearer $token").build()
        val socket = client.newWebSocket(request, object : WebSocketListener() {
            override fun onOpen(webSocket: WebSocket, response: Response) {
                trySend(Update(null, State.CONNECTED))
            }

            override fun onMessage(webSocket: WebSocket, text: String) {
                LiveEvent.decode(text)?.let { trySend(Update(it, State.CONNECTED)) }
            }

            override fun onClosed(webSocket: WebSocket, code: Int, reason: String) {
                close()
            }

            override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) {
                if (response?.code == 401) rejectedToken = token
                close()
            }
        })
        awaitClose { socket.close(1001, null) }
    }

    @Volatile private var rejectedToken: String? = null

    companion object {
        /** 1s, 2s, 4s … capped at 30s, ±20% jitter so phones don't reconnect in lockstep. */
        fun backoffMillis(attempt: Int, random: Random = Random.Default): Long {
            val base = min(30.0, 2.0.pow(attempt.coerceAtLeast(0).toDouble()))
            return (base * random.nextDouble(0.8, 1.2) * 1000).toLong()
        }
    }
}
