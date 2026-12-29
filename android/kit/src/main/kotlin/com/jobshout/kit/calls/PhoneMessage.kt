package com.jobshout.kit.calls

import kotlinx.serialization.Serializable

/**
 * What passes between this app and the server about calls. The same as the
 * browser's (web/nextjs/lib/phone/client.ts) and server/internal/phone/hub.go.
 */
@Serializable
data class PhoneMessage(
    val type: String,
    val call: String? = null,
    val to: String? = null,
    val with: Person? = null,
    val status: String? = null,
    val reason: String? = null,
    /** The AI Receptionist is putting this caller through. */
    val ai: Boolean? = null,
    val data: Signal? = null,
    /** For how many seconds the server keeps the call of someone who lost their line. */
    val keep: Int? = null,
    val ice: Ice? = null,
) {
    @Serializable
    data class Person(val id: String = "", val name: String = "", val guest: Boolean? = null)

    /** Passes to the other phone or browser as it is. */
    @Serializable
    data class Signal(
        val sdp: SessionDescription? = null,
        val ice: Candidate? = null,
        /** Counts the offers, so an answer to an old one is not taken for a new one's. */
        val n: Int? = null,
        /** Asks the caller, who makes the offers, for another. */
        val again: Boolean? = null,
    )
}

/** [type] is "offer" or "answer". */
@Serializable
data class SessionDescription(val type: String, val sdp: String)

/** An address at which a phone may be reached, as a browser writes it. */
@Serializable
data class Candidate(val candidate: String, val sdpMid: String? = null, val sdpMLineIndex: Int? = null)

/** The STUN and TURN servers of a call. [relay]: go only through the TURN server. */
@Serializable
data class Ice(val servers: List<Server> = emptyList(), val relay: Boolean? = null) {
    @Serializable
    data class Server(val urls: List<String>, val username: String? = null, val credential: String? = null)
}
