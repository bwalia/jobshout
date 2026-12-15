package com.jobshout.kit.chat

import com.jobshout.kit.AppEnvironment
import com.jobshout.kit.api.AccessTokenProvider
import com.jobshout.kit.api.ApiError
import com.jobshout.kit.api.Endpoints
import com.jobshout.kit.api.ErrorBody
import com.jobshout.kit.api.JobShoutJson
import com.jobshout.kit.api.SendChatMessageRequest
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.channels.awaitClose
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.callbackFlow
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import okhttp3.Call
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.contentOrNull
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicReference

/** One option of a `clarify` event: [label] is shown, [value] is sent back. */
data class ClarifyOption(val label: String, val value: String)

/**
 * One SSE event from `POST /chat/sessions/{id}/messages/stream`. Same fields as
 * iOS `ChatStreamEvent`; [type] is token, tool_call, tool_result, model,
 * confirmation, clarify, done or error.
 */
data class ChatStreamEvent(
    val type: String,
    val token: String? = null,
    val tool: String? = null,
    val label: String? = null,
    val status: String? = null,
    val error: String? = null,
    val model: String? = null,
    val confirmationToken: String? = null,
    val confirmationSummary: String? = null,
    val confirmationEffect: String? = null,
    val clarifyQuestion: String? = null,
    val clarifyOptions: List<ClarifyOption> = emptyList(),
    val doneMessage: String? = null,
) {
    companion object {
        /**
         * The event's JSON wins over the SSE `event:` line for the type, and a
         * missing type means a token (as on iOS). Blank or non-JSON data is no event.
         */
        fun parse(sseType: String, data: String): ChatStreamEvent? {
            val text = data.trim()
            if (text.isEmpty()) return null
            val obj = runCatching { JobShoutJson.parseToJsonElement(text) as? JsonObject }.getOrNull() ?: return null
            val type = obj.str("type") ?: sseType.trim().ifEmpty { null } ?: "token"
            val confirmation = obj["confirmation"] as? JsonObject
            val clarify = obj["clarify"] as? JsonObject
            val response = obj["response"] as? JsonObject
            val modelError = obj["model_error"] as? JsonObject
            return ChatStreamEvent(
                type = type,
                token = obj.str("token", keepBlank = true),
                tool = obj.str("tool"),
                label = obj.str("label"),
                status = obj.str("status"),
                // model_error.message is the plain-language reason; raw provider text never reaches it.
                error = modelError?.str("message") ?: obj.str("error"),
                model = obj.str("model"),
                confirmationToken = confirmation?.str("token"),
                confirmationSummary = confirmation?.str("summary"),
                confirmationEffect = confirmation?.str("effect"),
                clarifyQuestion = clarify?.str("question"),
                clarifyOptions = (clarify?.get("options") as? JsonArray).orEmpty().mapNotNull { o ->
                    val opt = o as? JsonObject ?: return@mapNotNull null
                    val label = opt.str("label") ?: return@mapNotNull null
                    val value = opt.str("value") ?: return@mapNotNull null
                    ClarifyOption(label, value)
                },
                doneMessage = response?.str("message"),
            )
        }

        private fun JsonObject.str(key: String, keepBlank: Boolean = false): String? {
            val v = (this[key] as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull ?: return null
            return if (keepBlank) v else v.trim().ifEmpty { null }
        }
    }
}

/**
 * Turns `text/event-stream` lines into events: `event:` names the next event,
 * `data:` lines accumulate, a blank line dispatches. Comment lines (`:`) are
 * ignored. Call [finish] at end of stream for an event with no trailing blank line.
 */
class SseParser {
    private var type = ""
    private val data = mutableListOf<String>()

    fun line(raw: String): ChatStreamEvent? {
        val line = raw.removeSuffix("\r")
        return when {
            line.isEmpty() -> dispatch()
            line.startsWith(":") -> null
            line.startsWith("event:") -> { type = line.removePrefix("event:").trim(); null }
            line.startsWith("data:") -> { data += line.removePrefix("data:").trim(); null }
            else -> null
        }
    }

    fun finish(): ChatStreamEvent? = dispatch()

    private fun dispatch(): ChatStreamEvent? {
        val event = ChatStreamEvent.parse(type, data.joinToString("\n"))
        type = ""
        data.clear()
        return event
    }
}

/**
 * SSE-over-POST for chat, like iOS `ChatStreamClient`: bearer token, one renewal
 * and retry on a 401, then events as they arrive. Cancelling the collector
 * cancels the HTTP call.
 */
class ChatStreamClient(
    private val environment: AppEnvironment,
    private val tokens: AccessTokenProvider,
    base: OkHttpClient,
) {
    // A turn can sit silent while a tool runs (the server caps a turn at 10 min),
    // so the stream gets a long read timeout instead of the API's 60 s.
    private val client = base.newBuilder().readTimeout(10, TimeUnit.MINUTES).build()

    fun stream(
        sessionId: String,
        content: String,
        confirmationToken: String? = null,
        displayContent: String? = null,
    ): Flow<ChatStreamEvent> = callbackFlow {
        val body = JobShoutJson.encodeToString(
            SendChatMessageRequest.serializer(),
            SendChatMessageRequest(
                content = content,
                confirmationToken = confirmationToken?.ifBlank { null },
                displayContent = displayContent?.ifBlank { null },
            ),
        )
        val url = environment.apiBaseUrl.newBuilder()
            .addPathSegments(Endpoints.streamChatMessage.resolve(sessionId))
            .build()
        fun request(token: String) = Request.Builder().url(url)
            .header("Authorization", "Bearer $token")
            .header("Accept", "text/event-stream")
            .post(body.toRequestBody(JSON))
            .build()

        // The read below blocks, so cancellation can't reach it by itself:
        // awaitClose cancels the call in flight, which ends the read.
        val active = AtomicReference<Call?>(null)
        fun execute(request: Request): Response = client.newCall(request).also { active.set(it) }.execute()

        val reader = launch(Dispatchers.IO) {
            try {
                val token = tokens.currentAccessToken() ?: throw ApiError.forStatus(401, null)
                var response = execute(request(token))
                if (response.code == 401) {
                    response.close()
                    if (!tokens.renewAccessToken(token)) throw ApiError.forStatus(401, null)
                    val renewed = tokens.currentAccessToken() ?: throw ApiError.forStatus(401, null)
                    response = execute(request(renewed))
                }
                response.use { r ->
                    if (!r.isSuccessful) {
                        val msg = runCatching { JobShoutJson.decodeFromString(ErrorBody.serializer(), r.body.string()).error }.getOrNull()
                        throw ApiError.forStatus(r.code, msg?.ifBlank { null })
                    }
                    val source = r.body.source()
                    val parser = SseParser()
                    while (true) {
                        val line = source.readUtf8Line() ?: break
                        parser.line(line)?.let { send(it) }
                    }
                    parser.finish()?.let { send(it) }
                }
                close()
            } catch (e: CancellationException) {
                throw e
            } catch (e: Throwable) {
                if (isActive) close(ApiError.from(e)) // after cancel, the IOException is ours
            }
        }
        awaitClose {
            active.get()?.cancel()
            reader.cancel()
        }
    }

    private companion object {
        val JSON = "application/json".toMediaType()
    }
}
