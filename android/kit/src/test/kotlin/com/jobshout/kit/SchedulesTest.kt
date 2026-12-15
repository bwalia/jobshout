package com.jobshout.kit

import com.jobshout.kit.api.Schedule
import com.jobshout.kit.domain.NewScheduleForm
import com.jobshout.kit.domain.Schedules
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.File

class SchedulesTest {
    private fun schedule(type: String = "cron", cron: String? = null, preset: String? = null, interval: Int? = null, status: String = "active") =
        Schedule(id = "s", name = "n", scheduleType = type, cronExpression = cron, schedulePreset = preset, intervalSeconds = interval, status = status)

    @Test
    fun presetsMatchTheSpecAndTheServer() {
        val spec = File(System.getProperty("openapi.spec")).readText()
        val enum = Regex("""schedule_preset:\s*\n\s*type: string\s*\n\s*enum: \[([^\]]+)]""").find(spec)!!.groupValues[1]
        assertEquals(enum.split(",").map { it.trim() }.toSet(), Schedules.presets.map { it.id }.toSet())

        // The server turns each preset into a cron; ours must agree, or describe() mislabels schedules.
        val go = File(System.getProperty("openapi.spec")).resolveSibling("../internal/handler/scheduler_handler.go").readText()
        Schedules.presets.forEach { p ->
            assertTrue("${p.id} → ${p.cron}", Regex("\"${p.id}\":\\s*\"${Regex.escape(p.cron)}\"").containsMatchIn(go))
        }
    }

    @Test
    fun describesSchedulesInWords() {
        assertEquals("Weekdays at 9am", Schedules.describe(schedule(preset = "weekdays_9am", cron = "0 9 * * 1-5")))
        assertEquals("Every morning at 9am", Schedules.describe(schedule(cron = "0 9 * * *")))   // made on the web, no preset
        assertEquals("Cron: 30 6 * * 2", Schedules.describe(schedule(cron = "30 6 * * 2")))
        assertEquals("Every 2 hours", Schedules.describe(schedule(type = "interval", interval = 7200)))
        assertEquals("Every minute", Schedules.describe(schedule(type = "interval", interval = 60)))
        assertEquals("Once", Schedules.describe(schedule(type = "once")))
    }

    @Test
    fun onlyActiveAndPausedSchedulesToggle() {
        assertEquals("Pause" to "paused", Schedules.toggle(schedule(status = "active")))
        assertEquals("Resume" to "active", Schedules.toggle(schedule(status = "paused")))
        assertNull(Schedules.toggle(schedule(status = "completed")))
    }

    @Test
    fun newScheduleNeedsAgentNameAndPrompt() {
        assertFalse(NewScheduleForm(name = "Daily digest", prompt = "Summarise").canSubmit)
        assertFalse(NewScheduleForm(agentId = "a", name = "D", prompt = "Summarise").canSubmit)
        assertFalse(NewScheduleForm(agentId = "a", name = "Daily digest", prompt = "  ").canSubmit)
        assertTrue(NewScheduleForm(agentId = "a", name = "Daily digest", prompt = "Summarise").canSubmit)
    }
}
