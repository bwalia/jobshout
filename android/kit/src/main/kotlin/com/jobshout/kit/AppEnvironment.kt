package com.jobshout.kit

import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrl

/**
 * A JobShout ring. The app talks to exactly one: every request, the
 * WebSocket and Google sign-in go to the same origin.
 */
enum class AppEnvironment(val displayName: String) {
    INT("Integration"),
    TEST("Test"),
    ACC("Acceptance"),
    PROD("Production"),

    /** A server on the developer's machine (`start-local.sh`). Debug builds only. */
    LOCAL("This computer");

    /** For [LOCAL]: the emulator reaches the host machine at 10.0.2.2. */
    var localHost: String = "10.0.2.2:8190"

    val host: String
        get() = when (this) {
            LOCAL -> localHost
            INT -> "int.jobshout.co.uk"
            TEST -> "test.jobshout.co.uk"
            ACC -> "acc.jobshout.co.uk"
            PROD -> "jobshout.co.uk"
        }

    private val secure get() = this != LOCAL

    val webBaseUrl: HttpUrl get() = "${if (secure) "https" else "http"}://$host/".toHttpUrl()
    val apiBaseUrl: HttpUrl get() = webBaseUrl.newBuilder().addPathSegments("api/v1/").build()
    val liveEventsUrl: String get() = "${if (secure) "wss" else "ws"}://$host/api/v1/ws"

    /** The internet phone's WebSocket. The ticket is for one use, so it may be in a URL. */
    fun phoneLineUrl(ticket: String): String =
        apiBaseUrl.newBuilder().addPathSegment("phone-line").addQueryParameter("ticket", ticket).build()
            .toString().replaceFirst("http", "ws")

    /** Agent profile Workspace tab on web, for builtins with an `AGENT_CLIENTS` UI. */
    fun agentWorkspaceUrl(agentId: String): HttpUrl = webBaseUrl.newBuilder()
        .addPathSegments("panel/agents").addPathSegment(agentId)
        .addQueryParameter("tab", "workspace").build()

    /** Google OAuth start for native apps (`native=1` → `jobshout://auth/google?ticket=…`). */
    fun googleStartUrl(intent: String = "login", orgName: String? = null): HttpUrl =
        apiBaseUrl.newBuilder().addPathSegments("auth/google/start")
            .addQueryParameter("intent", intent)
            .addQueryParameter("native", "1")
            .apply { orgName?.trim()?.takeIf { it.isNotEmpty() }?.let { addQueryParameter("org_name", it) } }
            .build()

    companion object {
        /** BuildConfig value → ring; anything unknown is prod, as on iOS. */
        fun from(raw: String?): AppEnvironment =
            entries.firstOrNull { it.name.equals(raw, ignoreCase = true) } ?: PROD
    }
}
