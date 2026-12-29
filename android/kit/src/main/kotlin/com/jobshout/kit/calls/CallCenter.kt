package com.jobshout.kit.calls

import com.jobshout.kit.api.JobShoutJson
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import java.time.Instant

/**
 * This phone's calls: one at a time. It keeps a line to the server while the
 * app is open or in a call, and during a call the sound to the other side.
 *
 * The rules are the browser's (web/nextjs/lib/phone/client.ts) and the
 * iPhone's (JobShoutCalls/CallCenter.swift). As there, the app may be woken by
 * a push for a call before it has a line, so what is to be said is worked out
 * anew whenever a line opens ([sync]).
 *
 * Everything runs on [scope]'s thread, the main one in the app.
 */
class CallCenter(
    private val scope: CoroutineScope,
    private val transport: CallTransport,
    private val maker: CallMediaMaker,
    private val timing: Timing = Timing(),
    private val now: () -> Long = { System.nanoTime() / 1_000_000 },
    /** A call began, in or out: time to show it outside the app. */
    private val began: () -> Unit = {},
    private val log: (String) -> Unit = {},
) {
    enum class Phase { INCOMING, CALLING, RINGING, CONNECTING, CONNECTED, RECONNECTING }

    data class Call(
        /** The server's id. Empty until it has named a call made here. */
        val id: String,
        val name: String,
        val phase: Phase,
        val muted: Boolean = false,
        val speaker: Boolean = false,
        val fromAi: Boolean = false,
        val guest: Boolean = false,
        val since: Instant? = null,
        val relayed: Boolean? = null,
    )

    data class Timing(
        /** Sound that has not started flowing by then will not. */
        val connect: Long = 20_000,
        /** Between tries to get a broken call going again. */
        val mend: Long = 4_000,
        /** The server stops ringing after 45 seconds at most. */
        val ring: Long = 60_000,
        val retry: Long = 1_000,
        /** A line that has not opened by then is on its way to nowhere. */
        val open: Long = 8_000,
    )

    private val _call = MutableStateFlow<Call?>(null)
    val call: StateFlow<Call?> = _call.asStateFlow()

    /** How the last call ended. */
    private val _note = MutableStateFlow("")
    val note: StateFlow<String> = _note.asStateFlow()

    /** Bumped when a call ends, for the history to be read again. */
    private val _ended = MutableStateFlow(0)
    val ended: StateFlow<Int> = _ended.asStateFlow()

    var online = false
        private set

    private var foreground = false
    private var socket: CallSocket? = null
    private var line: Job? = null

    /** Changes with every line, so that an old one is not listened to. */
    private var run = 0

    /** Changes with every call, so late answers to an old one are dropped. */
    private var turn = 0

    private var media: CallMedia? = null
    private var ice = Ice()
    private var keep = 0
    private val waiting = mutableListOf<Candidate>()

    /** Whether the other side's offer or answer is in, without which its addresses mean nothing. */
    private var described = false
    private var work: Job? = null
    private var clock: Job? = null
    private var mending: Job? = null

    /** Who a call made here is to. */
    private var peer = ""
    private var dialled = false
    private var accepting = false
    private var acceptSaid = false

    /** The caller makes the offers. */
    private var offers = false
    private var offer = 0
    private var offered: Long? = null

    /** Calls ended here that the server has not been told of yet: id to what to say. */
    private val goodbyes = mutableListOf<Pair<String, String>>()

    // The line

    /** Whether the app is open and its user has the phone. Closed, calls come by push. */
    fun setForeground(on: Boolean) {
        foreground = on
        if (on) connect() else if (!wanted) hangLine()
    }

    /** Signed out. */
    fun stop() {
        foreground = false
        end("")
        goodbyes.clear()
        hangLine()
    }

    private val wanted get() = foreground || _call.value != null || goodbyes.isNotEmpty()

    private fun hangLine() {
        run++
        line?.cancel()
        line = null
        socket?.close(goodbye = true)
        socket = null
        online = false
    }

    private fun connect() {
        if (line != null) return
        val mine = ++run
        line = scope.launch { keepLine(mine) }
        scope.launch {
            delay(timing.open)
            if (mine == run && line != null && !online) relink()
        }
    }

    /**
     * The phone has moved to another network. A line over the old one is dead,
     * often without saying so.
     */
    fun networkChanged() {
        val c = _call.value
        // The server ends a call that still rings elsewhere with its line.
        if (line == null || (c != null && dialled && (c.phase == Phase.CALLING || c.phase == Phase.RINGING))) return
        relink()
    }

    private suspend fun keepLine(mine: Int) {
        var wait = timing.retry
        while (mine == run && wanted) {
            try {
                val s = transport.open(transport.ticket())
                if (mine != run) return s.close(goodbye = false)
                socket = s
                s.opened()
                if (mine != run) return s.close(goodbye = false)
                online = true
                wait = timing.retry
                sync(fresh = true)
                closeIfDone()
                s.messages.collect { text ->
                    if (mine != run) return@collect
                    runCatching { JobShoutJson.decodeFromString(PhoneMessage.serializer(), text) }.getOrNull()?.let(::hear)
                }
            } catch (e: CancellationException) {
                throw e
            } catch (_: CallsOff) {
                if (mine != run) return
                foreground = false
                goodbyes.clear()
                if (_call.value != null) clear("Calls are not available for your account.")
                line = null
                return
            } catch (e: Exception) {
                log("line: ${e.javaClass.simpleName}")
            }
            if (mine != run) return
            socket?.close(goodbye = false)
            socket = null
            online = false
            // The server ends a call made here with its line. One that rings here
            // may still be waiting, and one that is kept can be taken up again.
            val c = _call.value
            if (c != null && ((dialled && (c.phase == Phase.CALLING || c.phase == Phase.RINGING)) || (media != null && keep == 0))) clear(why("dropped"))
            delay(wait)
            wait = minOf(wait * 2, timing.retry * if (_call.value == null) 30 else 2)
        }
        if (mine == run) line = null
    }

    /** A new line for the call. The old one may be dead without saying so. */
    private fun relink() {
        run++
        line?.cancel()
        line = null
        socket?.close(goodbye = false)
        socket = null
        online = false
        connect()
    }

    private fun say(m: PhoneMessage) {
        if (online) socket?.send(JobShoutJson.encodeToString(PhoneMessage.serializer(), m))
    }

    /** Tells the server where this phone stands. [fresh] is on a new line. */
    private fun sync(fresh: Boolean = false) {
        if (!online) return connect()
        for ((id, type) in goodbyes) {
            // Hanging up takes being in the call on this line.
            if (type == "hangup") say(PhoneMessage("resume", id))
            say(PhoneMessage(type, id))
        }
        goodbyes.clear()
        val c = _call.value ?: return
        when {
            c.id.isEmpty() -> if (!dialled) {
                dialled = true
                say(PhoneMessage("call", to = peer))
            }
            media != null -> if (fresh) say(PhoneMessage("resume", c.id))
            accepting -> {
                // Said on a line that was then lost: the server may have heard it.
                if (acceptSaid && fresh) say(PhoneMessage("resume", c.id))
                if (!acceptSaid || fresh) say(PhoneMessage("accept", c.id))
                acceptSaid = true
            }
            // Also asks: a call that is over by now is answered with "ended".
            c.phase == Phase.INCOMING -> say(PhoneMessage("ringing", c.id))
        }
    }

    private fun closeIfDone() {
        if (!wanted) hangLine()
    }

    // What people do

    fun dial(id: String, name: String) {
        if (_call.value != null) return
        if (!maker.microphone()) {
            _note.value = NO_MICROPHONE
            return
        }
        turn++
        _note.value = ""
        peer = id
        _call.value = Call("", name, Phase.CALLING)
        began()
        sync()
    }

    fun accept() {
        val c = _call.value ?: return
        if (c.phase != Phase.INCOMING) return
        if (!maker.microphone()) {
            goodbye(c.id, "reject")
            return clear(NO_MICROPHONE)
        }
        _call.value = c.copy(phase = Phase.CONNECTING)
        accepting = true
        startClock()
        sync()
    }

    /** Rejects a call that rings, and ends any other. */
    fun end() = end(if (_call.value?.phase == Phase.INCOMING) "You rejected the call." else "Call ended.")

    private fun end(note: String) {
        val c = _call.value ?: return
        if (c.id.isNotEmpty()) {
            // Accepted here, but the server does not know it yet.
            val unheard = media == null && !acceptSaid && (accepting || c.phase == Phase.INCOMING)
            goodbye(c.id, if (unheard) "reject" else "hangup")
        } else if (dialled) {
            // The server has not named the call yet: closing the line ends it.
            hangLine()
        }
        clear(note)
    }

    private fun goodbye(id: String, type: String) {
        if (online) say(PhoneMessage(type, id)) else goodbyes += id to type
    }

    fun setMuted(on: Boolean) {
        _call.update { it?.copy(muted = on) }
        media?.mute(on)
    }

    fun setSpeaker(on: Boolean) {
        if (_call.value == null) return
        _call.update { it?.copy(speaker = on) }
        maker.speaker(on)
    }

    // What the pushes and the server say

    /** A push woke the app for a call. */
    fun pushed(id: String, name: String, fromAi: Boolean) {
        if (_call.value != null) return
        ring(id, name, fromAi, guest = false)
        sync()
    }

    /** A push says a call is over. The line says so too, if there is one. */
    fun over(id: String) {
        val c = _call.value ?: return
        if (c.id == id && c.phase == Phase.INCOMING) clear("Missed call from ${c.name}.")
    }

    private fun ring(id: String, name: String, fromAi: Boolean, guest: Boolean) {
        val mine = ++turn
        _note.value = ""
        _call.value = Call(id, name, Phase.INCOMING, fromAi = fromAi, guest = guest)
        clock?.cancel()
        clock = scope.launch {
            delay(timing.ring)
            if (mine == turn && _call.value?.phase == Phase.INCOMING) clear("Missed call from $name.")
        }
        began()
    }

    private fun hear(m: PhoneMessage) {
        val c = _call.value
        if (m.type == "incoming" && m.call != null && m.with != null) {
            if (c != null && c.id != m.call) return
            if (c == null) ring(m.call, m.with.name, m.ai == true, m.with.guest == true)
            _call.update { it?.copy(guest = m.with.guest == true) }
            if (_call.value?.phase == Phase.INCOMING) say(PhoneMessage("ringing", m.call))
            return
        }
        if (m.type == "calling" && m.call != null) {
            if (c?.phase == Phase.CALLING && c.id.isEmpty()) _call.value = c.copy(id = m.call, name = m.with?.name ?: c.name)
            else say(PhoneMessage("hangup", m.call))
            return
        }
        if (m.type == "refused") {
            if (c?.phase == Phase.CALLING && c.id.isEmpty()) clear("The call did not go through: ${m.reason ?: "try again"}.")
            return
        }
        if (c == null || m.call == null || m.call != c.id) return
        val outgoing = c.phase == Phase.CALLING || c.phase == Phase.RINGING
        when (m.type) {
            "ringing" -> if (c.phase == Phase.CALLING) _call.value = c.copy(phase = Phase.RINGING)
            "accepted" -> if (media == null) {
                take(m)
                join(outgoing)
            }
            "resumed" -> {
                take(m)
                if (media == null) {
                    join(false)
                    say(PhoneMessage("signal", c.id, data = PhoneMessage.Signal(again = true)))
                } else {
                    media?.use(ice)
                    if (c.phase != Phase.CONNECTED) renew()
                }
            }
            "signal" -> m.data?.let { data -> next { signal(data) } }
            "ended" -> clear(
                when {
                    c.phase == Phase.INCOMING && m.reason != "elsewhere" -> "Missed call from ${c.name}."
                    m.status == "rejected" -> "${c.name} declined the call."
                    else -> why(m.reason)
                })
        }
    }

    // The other phone

    private fun take(m: PhoneMessage) {
        ice = m.ice ?: Ice()
        keep = m.keep ?: 0
    }

    private fun join(offers: Boolean) {
        val c = _call.value ?: return
        this.offers = offers
        _call.value = c.copy(phase = Phase.CONNECTING)
        val made = try {
            maker.make(ice)
        } catch (e: Exception) {
            log("media: ${e.message}")
            return unreachable()
        }
        media = made
        made.mute(c.muted)
        val mine = turn
        made.onCandidate = { if (mine == turn) say(PhoneMessage("signal", c.id, data = PhoneMessage.Signal(ice = it))) }
        made.onState = { if (mine == turn) changed(it) }
        startClock()
        if (offers) makeOffer(restart = false)
    }

    private fun startClock() {
        clock?.cancel()
        val mine = turn
        clock = scope.launch {
            delay(timing.connect)
            if (mine == turn) unreachable()
        }
    }

    private fun unreachable() {
        val c = _call.value ?: return
        goodbye(c.id, "hangup")
        clear("The two phones could not reach each other.")
    }

    private fun changed(s: CallMediaState) {
        val c = _call.value ?: return
        if (s != CallMediaState.CONNECTED) {
            if (c.since != null && keep > 0) mend() else if (s == CallMediaState.FAILED) unreachable()
            return
        }
        clock?.cancel()
        mending?.cancel()
        mending = null
        _call.value = c.copy(phase = Phase.CONNECTED, since = c.since ?: Instant.now())
        val mine = turn
        scope.launch {
            for (pause in listOf(0L, 3_000L)) { // it may settle on a better way just after connecting
                delay(pause)
                val relayed = media?.relayed()
                if (mine != turn || _call.value?.phase != Phase.CONNECTED) return@launch
                _call.update { it?.copy(relayed = relayed) }
            }
        }
    }

    /** The sound has stopped. Tries again until the server gives the call up. */
    private fun mend() {
        if (mending != null) return
        _call.update { it?.copy(phase = Phase.RECONNECTING, relayed = null) }
        val mine = turn
        val until = now() + keep * 1000L
        mending = scope.launch {
            var tries = 0
            while (mine == turn) {
                if (now() > until) {
                    _call.value?.let { goodbye(it.id, "hangup") }
                    clear(why("dropped"))
                    return@launch
                }
                // Every other time over a new line: the old one may be dead too.
                if (tries++ % 2 == 1) relink() else renew()
                delay(timing.mend)
            }
        }
    }

    /** Looks for a way to the other phone afresh, as after changing networks. */
    private fun renew() {
        val c = _call.value ?: return
        if (offers) makeOffer(restart = true) else say(PhoneMessage("signal", c.id, data = PhoneMessage.Signal(again = true)))
    }

    private fun makeOffer(restart: Boolean) {
        offered = now()
        next {
            val m = media ?: return@next
            val c = _call.value ?: return@next
            val sdp = m.offer(restart)
            if (media === m) say(PhoneMessage("signal", c.id, data = PhoneMessage.Signal(sdp = sdp, n = ++offer)))
        }
    }

    private suspend fun signal(data: PhoneMessage.Signal) {
        val m = media ?: return
        val c = _call.value ?: return
        if (data.again == true) {
            // Both sides notice a break: one new offer is enough.
            if (offers && (offered?.let { now() - it > timing.mend / 2 } != false)) makeOffer(restart = true)
            return
        }
        data.ice?.let {
            if (it.candidate.isNotEmpty()) if (described) m.add(it) else waiting += it
            return
        }
        val sdp = data.sdp ?: return
        if (sdp.type == "answer") {
            if (data.n != null && data.n != offer) return
            m.accept(sdp)
        } else {
            val answer = m.answer(sdp)
            if (media !== m) return
            say(PhoneMessage("signal", c.id, data = PhoneMessage.Signal(sdp = answer, n = data.n)))
        }
        described = true
        val all = waiting.toList()
        waiting.clear()
        all.forEach { m.add(it) }
    }

    /** One step at a time: an address must not overtake the offer it is for. */
    private fun next(step: suspend () -> Unit) {
        val mine = turn
        val before = work
        work = scope.launch {
            before?.join()
            if (mine != turn) return@launch
            try {
                step()
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                log("connecting: ${e.message}") // leaves the call to timing.connect
            }
        }
    }

    private fun clear(note: String) {
        turn++
        clock?.cancel()
        mending?.cancel()
        mending = null
        work = null
        media?.let {
            it.onState = null
            it.onCandidate = null
            it.close()
        }
        media = null
        waiting.clear()
        described = false
        ice = Ice()
        keep = 0
        peer = ""
        dialled = false
        accepting = false
        acceptSaid = false
        offers = false
        offer = 0
        offered = null
        _call.value = null
        _note.value = note
        _ended.update { it + 1 }
        if (online) closeIfDone() else if (wanted) connect()
    }

    companion object {
        const val NO_MICROPHONE = "Allow the microphone for JobShout in Settings, then try again."

        fun why(reason: String?) = when (reason) {
            "no_answer" -> "Nobody answered."
            "offline" -> "They cannot be reached right now."
            "busy" -> "They are on another call."
            "dropped" -> "Call ended: the connection was lost."
            "elsewhere" -> "Answered on another device."
            else -> "Call ended."
        }
    }
}
