package com.jobshout.kit

import com.jobshout.kit.api.AccessTokenProvider
import com.jobshout.kit.api.ApiError
import com.jobshout.kit.chat.ChatStreamClient
import com.jobshout.kit.chat.ChatStreamEvent
import com.jobshout.kit.chat.ChatTurn
import com.jobshout.kit.chat.ClarifyOption
import com.jobshout.kit.chat.SseParser
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.toList
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import mockwebserver3.MockResponse
import mockwebserver3.MockWebServer
import okhttp3.OkHttpClient
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Before
import org.junit.Test
import java.util.concurrent.TimeUnit

class ChatStreamTest {

    // ── Parsing ───────────────────────────────────────────────────────────────

    @Test
    fun parsesEveryEventTheServerSends() {
        val body = """
            event: model
            data: {"type":"model","model":"Fast model","provider":"ollama"}

            event: token
            data: {"type":"token","token":"Hel"}

            data: {"token":"lo "}

            : keepalive comment

            event: tool_call
            data: {"type":"tool_call","tool":"task_create","label":"Creating a task"}

            event: confirmation
            data: {"type":"confirmation","confirmation":{"token":"ct-1","summary":"Delete 3 tasks","effect":"This can't be undone"}}

            event: clarify
            data: {"type":"clarify","clarify":{"question":"Which project?","options":[{"label":"Website","value":"p-1"},{"label":"broken"}]}}

            event: done
            data: {"type":"done","response":{"message":"All set."}}
        """.trimIndent()
        val parser = SseParser()
        val events = body.lines().mapNotNull(parser::line) + listOfNotNull(parser.finish())

        assertEquals(listOf("model", "token", "token", "tool_call", "confirmation", "clarify", "done"), events.map { it.type })
        assertEquals("Fast model", events[0].model)
        assertEquals("lo ", events[2].token) // no type → token, and spaces inside a token survive
        assertEquals("Creating a task", events[3].label)
        assertEquals("ct-1", events[4].confirmationToken)
        assertEquals("Delete 3 tasks", events[4].confirmationSummary)
        assertEquals(listOf(ClarifyOption("Website", "p-1")), events[5].clarifyOptions) // an option without a value is dropped
        assertEquals("All set.", events[6].doneMessage)
    }

    @Test
    fun lastEventWithoutTrailingBlankLineStillArrives() {
        val parser = SseParser()
        assertNull(parser.line("event: done"))
        assertNull(parser.line("""data: {"type":"done"}"""))
        assertEquals("done", parser.finish()?.type)
    }

    @Test
    fun modelErrorMessageWinsOverRawError() {
        val e = ChatStreamEvent.parse("error",
            """{"type":"error","error":"couldn't send that message","model_error":{"code":"quota","message":"You've used this month's credits."}}""")
        assertEquals("You've used this month's credits.", e?.error)
        assertEquals("couldn't send that message", ChatStreamEvent.parse("error", """{"type":"error","error":"couldn't send that message"}""")?.error)
    }

    @Test
    fun blankOrBrokenDataIsNoEvent() {
        assertNull(ChatStreamEvent.parse("token", ""))
        assertNull(ChatStreamEvent.parse("token", "not json"))
        assertNull(ChatStreamEvent.parse("token", "[1,2]"))
    }

    @Test
    fun networkFailuresReadAsPlainLanguage() {
        assertEquals("The connection to JobShout was lost. Try again.",
            ApiError.from(java.net.SocketException("Software caused connection abort")).message)
        assertEquals("Couldn't reach JobShout. Check your connection and try again.",
            ApiError.from(java.net.ConnectException("Failed to connect to /10.0.2.2:8181")).message)
        assertEquals("Couldn't reach JobShout. Check your connection and try again.",
            ApiError.from(java.io.IOException("unexpected end of stream")).message)
    }

    // ── Turn state (same rules as iOS ChatSessionView.apply) ─────────────────

    @Test
    fun turnFollowsTheStream() {
        var t = ChatTurn.sending
        assertEquals("Thinking…", t.bubble)
        t = t.apply(ChatStreamEvent("tool_call", tool = "task_create"))
        assertEquals("Using task_create…", t.status)
        t = t.apply(ChatStreamEvent("tool_result"))
        assertEquals("Done with tool", t.status)
        t = t.apply(ChatStreamEvent("token", token = "Done: "))
        t = t.apply(ChatStreamEvent("token", token = "created."))
        assertEquals("Done: created.", t.bubble)
        assertNull(t.status)
        t = t.apply(ChatStreamEvent("done", doneMessage = "ignored when tokens arrived"))
        assertEquals("Done: created.", t.streaming)
    }

    @Test
    fun doneWithoutTokensShowsTheFinalMessage() {
        val t = ChatTurn.sending.apply(ChatStreamEvent("done", doneMessage = "Nothing to do."))
        assertEquals("Nothing to do.", t.bubble)
    }

    @Test
    fun confirmationClarifyAndErrorEndTheStatusLine() {
        val c = ChatTurn.sending.apply(ChatStreamEvent("confirmation", confirmationToken = "x"))
        assertEquals("x", c.confirmation?.confirmationToken); assertNull(c.status)
        val q = ChatTurn.sending.apply(ChatStreamEvent("clarify", clarifyQuestion = "Which?"))
        assertEquals("Which?", q.clarify?.clarifyQuestion); assertNull(q.status)
        val e = ChatTurn.sending.apply(ChatStreamEvent("error"))
        assertEquals("Chat failed", e.error); assertNull(e.bubble)
    }

    // ── HTTP ─────────────────────────────────────────────────────────────────

    private lateinit var server: MockWebServer
    private lateinit var env: AppEnvironment

    @Before
    fun startServer() {
        server = MockWebServer().apply { start() }
        env = AppEnvironment.LOCAL.apply { localHost = "${server.hostName}:${server.port}" }
    }

    @After
    fun stopServer() {
        server.close()
    }

    private class Tokens(var token: String, val renewTo: String?) : AccessTokenProvider {
        var renewals = 0
        override suspend fun currentAccessToken() = token
        override suspend fun renewAccessToken(failedToken: String?): Boolean {
            renewals++
            return renewTo?.also { token = it } != null
        }
    }

    private fun sse(vararg events: String) = MockResponse.Builder()
        .code(200).addHeader("Content-Type", "text/event-stream")
        .body(events.joinToString("") { "data: $it\n\n" }).build()

    @Test
    fun streamsEventsWithBearerAndBody() = runBlocking {
        server.enqueue(sse("""{"type":"token","token":"Hi"}""", """{"type":"done"}"""))
        val client = ChatStreamClient(env, Tokens("t1", null), OkHttpClient())

        val events = client.stream("s-1", "hello", confirmationToken = "ct", displayContent = "Hello!").toList()

        assertEquals(listOf("token", "done"), events.map { it.type })
        val req = server.takeRequest()
        assertEquals("/api/v1/chat/sessions/s-1/messages/stream", req.url.encodedPath)
        assertEquals("Bearer t1", req.headers["Authorization"])
        assertEquals("text/event-stream", req.headers["Accept"])
        val sent = req.body!!.utf8()
        assertTrue(sent, sent.contains("\"content\":\"hello\"") && sent.contains("\"source\":\"android\"")
            && sent.contains("\"confirmation_token\":\"ct\"") && sent.contains("\"display_content\":\"Hello!\""))
    }

    @Test
    fun renewsOnceAfter401AndRetries() = runBlocking {
        server.enqueue(MockResponse.Builder().code(401).body("""{"error":"expired"}""").build())
        server.enqueue(sse("""{"type":"done"}"""))
        val tokens = Tokens("old", "new")

        val events = ChatStreamClient(env, tokens, OkHttpClient()).stream("s-1", "hi").toList()

        assertEquals(listOf("done"), events.map { it.type })
        assertEquals(1, tokens.renewals)
        assertEquals("Bearer old", server.takeRequest().headers["Authorization"])
        assertEquals("Bearer new", server.takeRequest().headers["Authorization"])
    }

    @Test
    fun serverErrorBecomesApiErrorWithItsMessage() = runBlocking {
        server.enqueue(MockResponse.Builder().code(404).body("""{"error":"session not found"}""").build())
        try {
            ChatStreamClient(env, Tokens("t", null), OkHttpClient()).stream("gone", "hi").toList()
            fail("expected ApiError")
        } catch (e: ApiError) {
            assertEquals(404, e.status)
        }
    }

    @Test
    fun cancellingTheCollectorEndsAStalledStream() = runBlocking {
        // First event, then the server goes quiet for far longer than the test allows.
        server.enqueue(MockResponse.Builder().code(200)
            .body("data: {\"type\":\"token\",\"token\":\"a\"}\n\n" + "data: {\"type\":\"done\"}\n\n")
            .throttleBody(48, 30, TimeUnit.SECONDS)
            .build())
        val first = withTimeout(10_000) {
            ChatStreamClient(env, Tokens("t", null), OkHttpClient()).stream("s", "hi").first()
        }
        assertEquals("a", first.token)
    }
}
