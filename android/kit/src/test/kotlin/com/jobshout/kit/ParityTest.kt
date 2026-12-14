package com.jobshout.kit

import com.jobshout.kit.api.Agent
import com.jobshout.kit.api.Approval
import com.jobshout.kit.api.JobShoutJson
import com.jobshout.kit.api.Dates
import com.jobshout.kit.domain.AgentWebWorkspace
import com.jobshout.kit.live.LiveEvent
import com.jobshout.kit.live.LiveEventsClient
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.File
import kotlin.random.Random

class ParityTest {
    @Test
    fun workspaceBuiltinsMatchIos() {
        val swift = File(System.getProperty("openapi.spec")).parentFile.parentFile.parentFile
            .resolve("ios/JobShoutKit/Sources/JobShoutFeatures/Domain/AgentWebWorkspace.swift").readText()
        val ios = Regex("\"([a-z_]+)\",").findAll(swift.substringAfter("builtins").substringBefore("]"))
            .map { it.groupValues[1] }.toSet()
        assertEquals(ios, AgentWebWorkspace.builtins)
    }

    @Test
    fun agentDecodesLooselyAndReadsBuiltin() {
        val a = JobShoutJson.decodeFromString(Agent.serializer(),
            """{"id":"1","name":"Ada","role":"Writer","status":"brand_new","engine_type":"go","metadata":{"builtin":"article_writer","x":[1]}}""")
        assertEquals("article_writer", a.builtin)
        assertEquals("brand_new", a.status)
    }

    @Test
    fun approvalDecodesWithNulls() {
        val a = JobShoutJson.decodeFromString(Approval.serializer(),
            """{"id":"1","execution_id":"e","agent_id":"a","tool_name":"send_email","status":"pending","requested_at":"2026-12-14T08:00:00.123456Z","reason":null,"tool_input":{"to":"x"}}""")
        assertNotNull(Dates.parse(a.requestedAt))
    }

    @Test
    fun liveEventTopics() {
        assertEquals(LiveEvent.Topic.APPROVALS, LiveEvent.decode("""{"type":"approval.requested","payload":{"id":"x"}}""")!!.topic)
        assertEquals(LiveEvent.Topic.OTHER, LiveEvent.decode("""{"type":"metrics.updated"}""")!!.topic)
    }

    @Test
    fun backoffIsCappedWithJitter() {
        val r = Random(1)
        assertTrue(LiveEventsClient.backoffMillis(0, r) in 800..1200)
        assertTrue(LiveEventsClient.backoffMillis(20, r) in 24_000..36_000)
    }

    @Test
    fun datesAcceptOffsets() {
        assertNotNull(Dates.parse("2026-12-14T08:00:00+01:00"))
        assertNotNull(Dates.parse("2026-12-14T08:00:00Z"))
    }
}
