package com.jobshout.kit.calls

import kotlinx.coroutines.flow.Flow

// What CallCenter needs from the outside, so that its rules can be tested
// without a server, a microphone or a phone.

/** The phone is off on this server, or not for this person. */
class CallsOff : Exception()

/** The way to the server. */
interface CallTransport {
    /** A ticket for one socket. Throws [CallsOff] if this person has no phone. */
    suspend fun ticket(): String
    fun open(ticket: String): CallSocket
}

interface CallSocket {
    /** Returns once the server has taken the connection. */
    suspend fun opened()

    /** Ends, or throws, when the connection is gone. */
    val messages: Flow<String>
    fun send(text: String)

    /**
     * A goodbye ends a call on this line. Without one the server keeps it for a
     * while, for another line.
     */
    fun close(goodbye: Boolean)
}

enum class CallMediaState { CONNECTED, DISCONNECTED, FAILED }

/** The sound between the two phones (WebRTC). */
interface CallMedia {
    var onCandidate: ((Candidate) -> Unit)?
    var onState: ((CallMediaState) -> Unit)?
    fun use(ice: Ice)
    suspend fun offer(restart: Boolean): SessionDescription
    suspend fun answer(offer: SessionDescription): SessionDescription
    suspend fun accept(answer: SessionDescription)
    suspend fun add(candidate: Candidate)
    fun mute(on: Boolean)

    /** Whether the sound goes through a TURN server. Null if not known. */
    suspend fun relayed(): Boolean?
    fun close()
}

interface CallMediaMaker {
    /** Whether the app may use the microphone. The screens ask for it. */
    fun microphone(): Boolean
    fun make(ice: Ice): CallMedia
    fun speaker(on: Boolean)
}
