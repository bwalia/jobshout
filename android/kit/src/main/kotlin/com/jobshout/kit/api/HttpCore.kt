package com.jobshout.kit.api

import com.jobshout.kit.AppEnvironment
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.withContext
import kotlinx.serialization.KSerializer
import kotlinx.serialization.json.Json
import okhttp3.Call
import okhttp3.Callback
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import java.io.IOException
import java.util.concurrent.TimeUnit
import kotlin.coroutines.resume
import kotlin.coroutines.resumeWithException

/** Supplies and renews the bearer token. Implemented by [com.jobshout.kit.auth.SessionManager]. */
interface AccessTokenProvider {
    suspend fun currentAccessToken(): String?

    /** Called after a 401 made with [failedToken]. True when a newer token is available. */
    suspend fun renewAccessToken(failedToken: String?): Boolean
}

val JobShoutJson = Json {
    ignoreUnknownKeys = true
    explicitNulls = false
    coerceInputValues = true
    encodeDefaults = true
}

/**
 * One request path for every call: attaches `Authorization: Bearer`, and on a
 * 401 renews the token once and retries. Public endpoints go out without a token.
 */
class HttpCore(
    private val environment: AppEnvironment,
    private val tokens: AccessTokenProvider?,
    val client: OkHttpClient = defaultClient(),
) {
    suspend fun <T> call(
        endpoint: Endpoint,
        response: KSerializer<T>?,
        pathArgs: List<String> = emptyList(),
        query: Map<String, String?> = emptyMap(),
        body: String? = null,
    ): T? {
        val url = environment.apiBaseUrl.newBuilder()
            .addPathSegments(endpoint.resolve(*pathArgs.toTypedArray()))
            .apply { query.forEach { (k, v) -> if (v != null) addQueryParameter(k, v) } }
            .build()
        val base = Request.Builder().url(url)
            .header("Accept", "application/json")
            .method(endpoint.method, body?.toRequestBody(JSON_MEDIA) ?: if (endpoint.method in BODY_METHODS) EMPTY_BODY else null)

        if (endpoint.public || tokens == null) return handle(execute(base.build()), response)

        val token = tokens.currentAccessToken()
        val first = execute(base.authorized(token).build())
        if (first.code != 401) return handle(first, response)
        first.close()
        if (!tokens.renewAccessToken(token)) throw ApiError.forStatus(401, null)
        val renewed = tokens.currentAccessToken()
        return handle(execute(base.authorized(renewed).build()), response)
    }

    private fun Request.Builder.authorized(token: String?) =
        apply { if (token != null) header("Authorization", "Bearer $token") }

    private suspend fun <T> handle(r: Response, serializer: KSerializer<T>?): T? = withContext(Dispatchers.IO) {
        r.use {
            val text = it.body.string()
            if (!it.isSuccessful) {
                val msg = runCatching { JobShoutJson.decodeFromString(ErrorBody.serializer(), text).error }.getOrNull()
                throw ApiError.forStatus(it.code, msg)
            }
            if (serializer == null || text.isBlank()) null else JobShoutJson.decodeFromString(serializer, text)
        }
    }

    private suspend fun execute(request: Request): Response = suspendCancellableCoroutine { cont ->
        val call = client.newCall(request)
        cont.invokeOnCancellation { call.cancel() }
        call.enqueue(object : Callback {
            override fun onFailure(call: Call, e: IOException) = cont.resumeWithException(e)
            // If the caller was cancelled as the response arrived, nobody reads it. The
            // cancel handler runs on the caller's dispatcher (Main for screens), and
            // closing a chunked body drains the socket, which Android forbids on Main
            // (NetworkOnMainThreadException crashes the app). Close it off the caller.
            override fun onResponse(call: Call, response: Response) =
                cont.resume(response) { _, _, _ -> client.dispatcher.executorService.execute { response.close() } }
        })
    }

    companion object {
        private val JSON_MEDIA = "application/json".toMediaType()
        private val EMPTY_BODY = ByteArray(0).toRequestBody(null)
        private val BODY_METHODS = setOf("POST", "PUT", "PATCH")

        fun defaultClient(): OkHttpClient = OkHttpClient.Builder()
            .connectTimeout(15, TimeUnit.SECONDS)
            .readTimeout(60, TimeUnit.SECONDS)
            .pingInterval(25, TimeUnit.SECONDS) // WebSocket keepalive, as on iOS
            .build()
    }
}
