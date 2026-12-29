package com.jobshout.kit.api

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

@Serializable
data class PhoneApp(val enabled: Boolean = false)

@Serializable
data class PhoneTicket(val ticket: String)

/** Someone who can be called. [reachable]: they can be rung while JobShout is closed. */
@Serializable
data class PhonePerson(
    val id: String,
    val name: String = "",
    val online: Boolean = false,
    val me: Boolean = false,
    val reachable: Boolean = false,
    val guest: Boolean = false,
)

@Serializable
data class PhoneCall(
    val id: String,
    val outgoing: Boolean,
    val with: PhonePerson,
    val status: String,
    val reason: String? = null,
    /** Nobody answered and the AI Receptionist took over. */
    val ai: Boolean = false,
    /** The AI Receptionist put the caller through. */
    @SerialName("from_ai") val fromAi: Boolean = false,
    @SerialName("started_at") val startedAt: String,
    @SerialName("answered_at") val answeredAt: String? = null,
    @SerialName("ended_at") val endedAt: String? = null,
)
