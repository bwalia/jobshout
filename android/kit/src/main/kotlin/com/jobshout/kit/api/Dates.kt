package com.jobshout.kit.api

import java.time.Duration
import java.time.Instant
import java.time.OffsetDateTime
import java.time.format.DateTimeFormatter

object Dates {
    /** RFC 3339 with or without fractional seconds or a numeric offset. */
    fun parse(raw: String?): Instant? = raw?.let {
        runCatching { OffsetDateTime.parse(it, DateTimeFormatter.ISO_OFFSET_DATE_TIME).toInstant() }.getOrNull()
    }

    /** "just now", "5 min ago", "3 h ago", "2 d ago". */
    fun relative(instant: Instant?, now: Instant = Instant.now()): String {
        if (instant == null) return ""
        val d = Duration.between(instant, now)
        val future = d.isNegative
        val s = d.abs().seconds
        val text = when {
            s < 45 -> return "just now"
            s < 3600 -> "${(s + 30) / 60} min"
            s < 86_400 -> "${s / 3600} h"
            else -> "${s / 86_400} d"
        }
        return if (future) "in $text" else "$text ago"
    }
}
