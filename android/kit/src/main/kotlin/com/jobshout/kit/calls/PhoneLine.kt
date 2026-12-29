package com.jobshout.kit.calls

import com.jobshout.kit.AppEnvironment
import com.jobshout.kit.api.ApiError
import com.jobshout.kit.api.PlatformApi
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.receiveAsFlow
import kotlinx.coroutines.withContext
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import java.io.IOException

/** The way to the server: a ticket from the API, then `GET /phone-line?ticket=…`. */
class PhoneTransport(
    private val environment: AppEnvironment,
    private val api: PlatformApi,
    private val client: OkHttpClient,
) : CallTransport {
    // Off the main thread: woken by a push, the sign-in is still to be read.
    override suspend fun ticket(): String = withContext(Dispatchers.IO) {
        try {
            api.phoneTicket()
        } catch (e: ApiError) {
            // Off here, not for this person, or signed out.
            throw if (e.status in setOf(401, 403, 404)) CallsOff() else e
        }
    }

    override fun open(ticket: String): CallSocket = PhoneLine(client, environment.phoneLineUrl(ticket))
}

private class PhoneLine(client: OkHttpClient, url: String) : CallSocket {
    private val open = CompletableDeferred<Unit>()
    private val heard = Channel<String>(Channel.UNLIMITED)
    override val messages: Flow<String> = heard.receiveAsFlow()

    private val socket = client.newWebSocket(Request.Builder().url(url).build(), object : WebSocketListener() {
        override fun onOpen(webSocket: WebSocket, response: Response) {
            open.complete(Unit)
        }

        override fun onMessage(webSocket: WebSocket, text: String) {
            heard.trySend(text)
        }

        override fun onClosing(webSocket: WebSocket, code: Int, reason: String) {
            webSocket.close(1000, null)
            gone(null)
        }

        override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) = gone(t)

        fun gone(t: Throwable?) {
            open.completeExceptionally(t ?: IOException("closed"))
            heard.close(t)
        }
    })

    override suspend fun opened() = open.await()

    override fun send(text: String) {
        socket.send(text)
    }

    override fun close(goodbye: Boolean) {
        // 4000 is not a goodbye to the server, which then keeps an answered call.
        socket.close(if (goodbye) 1000 else 4000, null)
    }
}
