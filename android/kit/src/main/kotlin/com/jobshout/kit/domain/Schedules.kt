package com.jobshout.kit.domain

import com.jobshout.kit.api.Schedule

/** Schedule presets and how a schedule reads to a person. */
object Schedules {
    /** The spec's `schedule_preset` enum with the server's cron for each (scheduler_handler.go), in iOS order. */
    data class Preset(val id: String, val label: String, val cron: String)

    val presets = listOf(
        Preset("every_5m", "Every 5 minutes", "*/5 * * * *"),
        Preset("every_15m", "Every 15 minutes", "*/15 * * * *"),
        Preset("hourly", "Hourly", "0 * * * *"),
        Preset("every_morning_9am", "Every morning at 9am", "0 9 * * *"),
        Preset("every_morning_10am", "Every morning at 10am", "0 10 * * *"),
        Preset("every_midnight", "Every midnight", "0 0 * * *"),
        Preset("weekdays_9am", "Weekdays at 9am", "0 9 * * 1-5"),
        Preset("weekly_monday_9am", "Mondays at 9am", "0 9 * * 1"),
    )

    const val DEFAULT_PRESET = "every_morning_9am"

    /** "Every morning at 9am" rather than `cron · 0 9 * * * · every_morning_9am`. */
    fun describe(s: Schedule): String {
        presets.firstOrNull { it.id == s.schedulePreset }?.let { return it.label }
        return when (s.scheduleType) {
            "interval" -> s.intervalSeconds?.let { every(it) } ?: "On an interval"
            "once" -> "Once"
            else -> {
                val cron = s.cronExpression?.trim().orEmpty()
                presets.firstOrNull { it.cron == cron }?.label ?: if (cron.isEmpty()) "Scheduled" else "Cron: $cron"
            }
        }
    }

    private fun every(seconds: Int): String = when {
        seconds % 86_400 == 0 -> plural(seconds / 86_400, "day")
        seconds % 3_600 == 0 -> plural(seconds / 3_600, "hour")
        seconds % 60 == 0 -> plural(seconds / 60, "minute")
        else -> plural(seconds, "second")
    }

    private fun plural(n: Int, unit: String) = if (n == 1) "Every $unit" else "Every $n ${unit}s"

    /** The action a schedule offers: pause an active one, resume a paused one, nothing once it's finished. */
    fun toggle(s: Schedule): Pair<String, String>? = when (s.status) {
        "active" -> "Pause" to "paused"
        "paused" -> "Resume" to "active"
        else -> null
    }
}

/** New schedule: an agent, a 2+ character name (spec minLength) and something to tell the agent. */
data class NewScheduleForm(
    val agentId: String? = null,
    val name: String = "",
    val prompt: String = "",
    val preset: String = Schedules.DEFAULT_PRESET,
) {
    val canSubmit: Boolean
        get() = agentId != null && name.trim().length >= 2 && prompt.isNotBlank()
}
