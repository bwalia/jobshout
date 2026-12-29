package com.jobshout.kit

import com.jobshout.kit.api.JobShoutJson
import com.jobshout.kit.calls.CallCenter
import com.jobshout.kit.calls.CallCenter.Phase
import com.jobshout.kit.calls.CallMedia
import com.jobshout.kit.calls.CallMediaMaker
import com.jobshout.kit.calls.CallMediaState
import com.jobshout.kit.calls.CallSocket
import com.jobshout.kit.calls.CallTransport
import com.jobshout.kit.calls.CallsOff
import com.jobshout.kit.calls.Candidate
import com.jobshout.kit.calls.Ice
import com.jobshout.kit.calls.PhoneMessage
import com.jobshout.kit.calls.SessionDescription
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.awaitCancellation
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.flow.receiveAsFlow
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.currentTime
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.yield
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.IOException

/** The same cases as the iPhone's CallCenterTests. */
@OptIn(ExperimentalCoroutinesApi::class)
class CallCenterTest {
    private class FakeSocket : CallSocket {
        private val heard = Channel<String>(Channel.UNLIMITED)
        override val messages = heard.receiveAsFlow()
        val said = mutableListOf<PhoneMessage>()

        /** Whether it was closed with a goodbye. Null while open. */
        var closed: Boolean? = null
        val types get() = said.map { it.type }
        override suspend fun opened() {}
        override fun send(text: String) { said += JobShoutJson.decodeFromString(PhoneMessage.serializer(), text) }
        override fun close(goodbye: Boolean) {
            if (closed == null) closed = goodbye
            heard.close()
        }
        fun hears(json: String) { heard.trySend(json) }
        fun lose() { heard.close(IOException("lost")) }
    }

    private class FakeServer : CallTransport {
        val sockets = mutableListOf<FakeSocket>()
        var off = false
        var up = true

        /** Takes the question and never answers. */
        var stuck = false
        override suspend fun ticket(): String = if (stuck) awaitCancellation() else if (off) throw CallsOff() else if (!up) throw IOException("offline") else "t"
        override fun open(ticket: String) = FakeSocket().also { sockets += it }
    }

    private class FakeMedia(var ice: Ice) : CallMedia {
        override var onCandidate: ((Candidate) -> Unit)? = null
        override var onState: ((CallMediaState) -> Unit)? = null
        val log = mutableListOf<String>()
        override fun use(ice: Ice) { this.ice = ice; log += "ice" }
        override suspend fun offer(restart: Boolean) = SessionDescription("offer", "mine").also { log += if (restart) "restart" else "offer" }
        override suspend fun answer(offer: SessionDescription): SessionDescription {
            yield()
            log += "answer ${offer.sdp}"
            return SessionDescription("answer", "mine")
        }
        override suspend fun accept(answer: SessionDescription) { yield(); log += "accept ${answer.sdp}" }
        override suspend fun add(candidate: Candidate) { log += "add ${candidate.candidate}" }
        override fun mute(on: Boolean) { log += "mute $on" }
        override suspend fun relayed() = true
        override fun close() { log += "close" }
    }

    private class Rig(val test: TestScope) : CallMediaMaker {
        val server = FakeServer()
        val media = mutableListOf<FakeMedia>()
        var allowed = true
        var began = 0
        var loud = false
        val center = CallCenter(test.backgroundScope, server, this, now = { test.currentTime }, began = { began++ })
        val call get() = center.call.value
        val note get() = center.note.value
        override fun microphone() = allowed
        override fun make(ice: Ice) = FakeMedia(ice).also { media += it }
        override fun speaker(on: Boolean) { loud = on }

        fun line(): FakeSocket {
            test.runCurrent()
            assertTrue("no line", center.online)
            return server.sockets.last()
        }

        /** Woken by a push, answered, and talking. */
        fun talking(keep: Boolean = true): FakeSocket {
            center.pushed(ID, "Ben", false)
            center.accept()
            val s = line()
            s.hears(m("accepted", if (keep) ICE else ""))
            s.hears(m("signal", ""","data":{"sdp":{"type":"offer","sdp":"theirs"},"n":1}"""))
            test.runCurrent()
            media[0].onState!!(CallMediaState.CONNECTED)
            assertEquals(Phase.CONNECTED, call?.phase)
            return s
        }

        fun dialled(): FakeSocket {
            center.setForeground(true)
            val s = line()
            center.dial("ben-id", "Ben")
            assertEquals("ben-id", s.said.single().to)
            return s
        }
    }

    private fun rig(body: Rig.() -> Unit) = runTest { Rig(this).body() }

    private companion object {
        const val ID = "0b5f1c1e-6d1f-4f0c-9a57-1c2d3e4f5a6b"
        const val ICE = ""","keep":30,"ice":{"servers":[{"urls":["stun:s"]},{"urls":["turn:t"],"username":"u","credential":"c"}]}"""
        fun m(type: String, more: String = "") = """{"type":"$type","call":"$ID"$more}"""
    }

    @Test fun callsSomeone() = rig {
        val s = dialled()
        assertEquals(1, began)
        s.hears(m("calling", ""","with":{"id":"ben-id","name":"Ben Caller"}"""))
        s.hears(m("ringing"))
        test.runCurrent()
        assertEquals("Ben Caller" to Phase.RINGING, call?.let { it.name to it.phase })
        s.hears(m("accepted", ICE))
        test.runCurrent()
        assertEquals("mine" to 1, s.said.last().data.let { it?.sdp?.sdp to it?.n })
        assertEquals("c", media[0].ice.servers[1].credential)
        // An address that comes before the answer waits for it; an old answer is not taken.
        s.hears(m("signal", ""","data":{"ice":{"candidate":"early","sdpMid":"0","sdpMLineIndex":0,"usernameFragment":"x"}}"""))
        s.hears(m("signal", ""","data":{"sdp":{"type":"answer","sdp":"old"},"n":7}"""))
        s.hears(m("signal", ""","data":{"sdp":{"type":"answer","sdp":"theirs"},"n":1}"""))
        s.hears(m("signal", ""","data":{"ice":{"candidate":""}}"""))
        s.hears(m("signal", ""","data":{"ice":{"candidate":"late"}}"""))
        test.runCurrent()
        assertEquals(listOf("mute false", "offer", "accept theirs", "add early", "add late"), media[0].log)
        media[0].onCandidate!!(Candidate("here", "0", 0))
        assertEquals("here", s.said.last().data?.ice?.candidate)
        media[0].onState!!(CallMediaState.CONNECTED)
        test.runCurrent()
        assertEquals(true, call?.relayed)
        center.setMuted(true)
        center.setSpeaker(true)
        assertTrue(call!!.muted && call!!.speaker && loud && media[0].log.last() == "mute true")
        center.end()
        assertEquals("hangup", s.said.last().type)
        assertEquals("close", media[0].log.last())
        assertNull(call)
        assertNull("the line stays while the app is open", s.closed)
        center.setForeground(false)
        assertEquals("closed, the server must push", true, s.closed)
    }

    @Test fun wokenAnsweredAndHungUp() = rig {
        val s = talking()
        assertEquals(listOf("accept", "signal"), s.types)
        assertEquals("answer" to 1, s.said[1].data.let { it?.sdp?.type to it?.n })
        center.setForeground(true)
        center.setForeground(false)
        assertNull("a call goes on with the phone locked", s.closed)
        s.hears(m("ended", ""","status":"ended","reason":"hung_up""""))
        test.runCurrent()
        assertNull(call)
        assertEquals(true, s.closed)
    }

    @Test fun wokenTooLate() = rig {
        center.pushed(ID, "Ben", true)
        assertEquals("shown at once", 1, began)
        val s = line()
        assertEquals("ringing" to ID, s.said.single().let { it.type to it.call })
        s.hears(m("ended", ""","status":"missed","reason":"cancelled""""))
        test.runCurrent()
        assertEquals("Missed call from Ben.", note)
        assertNull(call)
    }

    @Test fun pushAndLineTellOfOneCall() = rig {
        center.setForeground(true)
        val s = line()
        s.hears(m("incoming", ""","with":{"id":"0","name":"Cara","guest":true},"ai":true"""))
        test.runCurrent()
        center.pushed(ID, "Cara", true)
        assertEquals(1, began)
        assertTrue(call!!.guest && call!!.fromAi)
        s.hears(m("ended", ""","status":"ended","reason":"elsewhere""""))
        test.runCurrent()
        assertEquals("Answered on another device.", note)
    }

    @Test fun pushSaysItIsOver() = rig {
        server.up = false
        center.pushed(ID, "Ben", false)
        center.over("another")
        assertEquals(Phase.INCOMING, call?.phase)
        center.over(ID)
        assertNull(call)
        server.up = true
        talking()
        center.over(ID) // it says so to every phone, also the one that answered
        assertEquals(Phase.CONNECTED, call?.phase)
    }

    @Test fun anotherCallWhileTalking() = rig {
        talking()
        center.pushed("another", "Dan", false)
        assertEquals(ID, call?.id)
        assertEquals(1, began)
    }

    @Test fun rejectedBeforeThereIsALine() = rig {
        server.up = false
        center.pushed(ID, "Ben", false)
        center.end()
        assertNull(call)
        server.up = true
        test.advanceTimeBy(1_100)
        val s = server.sockets.single()
        assertEquals(listOf(PhoneMessage("reject", ID)), s.said)
        assertEquals("nothing left to say", true, s.closed)
    }

    @Test fun lineLostWhileTalking() = rig {
        talking().lose()
        server.up = false
        test.runCurrent()
        assertEquals("the sound does not need the line", Phase.CONNECTED, call?.phase)
        server.up = true
        test.advanceTimeBy(1_100)
        val s = line()
        assertEquals(listOf("resume"), s.types)
        s.hears(m("resumed", ICE))
        test.runCurrent()
        assertTrue("ice" in media[0].log)
        // Hung up here while the line is down: the server hears of it later.
        s.lose()
        server.up = false
        test.runCurrent()
        center.end()
        server.up = true
        test.advanceTimeBy(5_000)
        assertEquals(listOf("resume", "hangup"), server.sockets.last().types)
    }

    @Test fun newNetwork() = rig {
        val s = talking()
        center.networkChanged()
        assertEquals("resume", line().types.first())
        assertEquals("a goodbye would end the call", false, s.closed)
        assertEquals(Phase.CONNECTED, call?.phase)
        // Hung up while the way to the server is a dead end.
        server.stuck = true
        center.networkChanged()
        center.end()
        test.runCurrent()
        server.stuck = false
        test.advanceTimeBy(8_100)
        assertEquals(listOf("resume", "hangup"), server.sockets.last().types)
    }

    @Test fun newNetworkWhileCalling() = rig {
        val s = dialled()
        center.networkChanged()
        test.runCurrent()
        assertNull("the server would end the call with its line", s.closed)
    }

    @Test fun lineLostWithoutKeeping() = rig {
        talking(keep = false).lose()
        test.runCurrent()
        assertNull(call)
        assertTrue(note.contains("connection was lost"))
    }

    @Test fun changesNetwork() = rig {
        val s = talking()
        media[0].onState!!(CallMediaState.DISCONNECTED)
        test.runCurrent()
        assertEquals(Phase.RECONNECTING, call?.phase)
        assertEquals("asks for a new offer", true, s.said.last().data?.again)
        test.advanceTimeBy(4_100)
        assertEquals("a goodbye would end the call", false, s.closed)
        assertEquals("resume", line().types.first())
        media[0].onState!!(CallMediaState.CONNECTED)
        val n = server.sockets.size
        test.advanceTimeBy(20_000)
        assertEquals(Phase.CONNECTED, call?.phase)
        assertEquals("stopped trying", n, server.sockets.size)
    }

    @Test fun callerMakesOneNewOffer() = rig {
        val s = dialled()
        s.hears(m("calling"))
        s.hears(m("accepted", ICE))
        test.runCurrent()
        media[0].onState!!(CallMediaState.CONNECTED)
        test.advanceTimeBy(3_000)
        repeat(2) { s.hears(m("signal", ""","data":{"again":true}""")) }
        test.runCurrent()
        assertEquals(2, s.said.last().data?.n)
        assertEquals(1, media[0].log.count { it == "restart" })
    }

    @Test fun givesUpOnABrokenCall() = rig {
        talking()
        media[0].onState!!(CallMediaState.DISCONNECTED)
        test.advanceTimeBy(29_000)
        assertEquals(Phase.RECONNECTING, call?.phase)
        test.advanceTimeBy(5_000)
        assertNull(call)
        assertTrue(note.contains("connection was lost"))
    }

    @Test fun acceptLostOnTheWay() = rig {
        center.pushed(ID, "Ben", false)
        center.accept()
        line().lose()
        test.advanceTimeBy(1_100)
        val s = line()
        assertEquals(listOf("resume", "accept"), s.types)
        s.hears(m("resumed", ICE)) // it had heard it
        test.runCurrent()
        assertEquals("the offer was missed", true, s.said.last().data?.again)
    }

    @Test fun neverConnects() = rig {
        val s = dialled()
        s.hears(m("calling"))
        s.hears(m("accepted"))
        test.advanceTimeBy(21_000)
        assertEquals("hangup", s.said.last().type)
        assertTrue(note.contains("could not reach each other"))
    }

    @Test fun ringsOut() = rig {
        server.up = false
        center.pushed(ID, "Ben", false)
        test.advanceTimeBy(61_000)
        assertNull(call)
    }

    @Test fun givesUpBeforeTheServerNamesTheCall() = rig {
        val s = dialled()
        center.end()
        assertEquals("ends it: there is no id to hang up", true, s.closed)
        assertEquals(2, line().let { server.sockets.size })
        assertNull(call)
    }

    @Test fun refusedByTheServer() = rig {
        dialled().hears("""{"type":"refused","reason":"they cannot be called"}""")
        test.runCurrent()
        assertTrue(note.contains("they cannot be called"))
        assertNull(call)
    }

    @Test fun noMicrophone() = rig {
        allowed = false
        center.setForeground(true)
        val s = line()
        center.dial("b", "Ben")
        assertNull(call)
        assertEquals(0, began)
        assertTrue(note.contains("microphone"))
        center.pushed(ID, "Ben", false)
        center.accept()
        assertEquals("reject", s.said.last().type)
        assertNull(call)
    }

    @Test fun off() = rig {
        server.off = true
        center.setForeground(true)
        test.runCurrent()
        assertTrue(server.sockets.isEmpty())
        center.pushed(ID, "Ben", false)
        test.runCurrent()
        assertNull(call)
    }

    @Test fun signedOut() = rig {
        val s = talking()
        center.stop()
        assertNull(call)
        assertEquals("hangup", s.said.last().type)
        assertEquals(true, s.closed)
    }
}
