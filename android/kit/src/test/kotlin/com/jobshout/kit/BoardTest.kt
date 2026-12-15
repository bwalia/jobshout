package com.jobshout.kit

import com.jobshout.kit.api.WorkTask
import com.jobshout.kit.domain.Board
import com.jobshout.kit.domain.NewTaskForm
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.File

class BoardTest {
    private fun task(id: String, status: String, updated: String) =
        WorkTask(id = id, title = id, status = status, updatedAt = updated)

    @Test
    fun columnsAreTheSpecTaskStatusesInOrder() {
        val spec = File(System.getProperty("openapi.spec")).readText()
        val enum = Regex("""TaskStatus:\s*\n\s*type: string\s*\n\s*enum: \[([^\]]+)]""").find(spec)!!.groupValues[1]
        assertEquals(enum.split(",").map { it.trim() }, Board.columns.map { it.status })
    }

    @Test
    fun groupsNewestFirstAndDropsUnknownStatuses() {
        val grouped = Board.group(listOf(
            task("old", "todo", "2026-12-01T10:00:00Z"),
            task("new", "todo", "2026-12-14T10:00:00Z"),
            task("x", "archived", "2026-12-14T10:00:00Z"),
            task("d", "done", "2026-12-10T10:00:00Z"),
        )).toMap().mapKeys { it.key.status }
        assertEquals(5, grouped.size)
        assertEquals(listOf("new", "old"), grouped["todo"]!!.map { it.id })
        assertEquals(listOf("d"), grouped["done"]!!.map { it.id })
        assertTrue(grouped["backlog"]!!.isEmpty())
        assertTrue(grouped.values.flatten().none { it.id == "x" })
    }

    @Test
    fun aCardMovesToEveryOtherColumn() {
        assertEquals(listOf("backlog", "todo", "review", "done"),
            Board.moves(task("t", "in_progress", "2026-12-14T10:00:00Z")).map { it.status })
    }

    @Test
    fun newTaskNeedsATwoCharacterTitleAndAProject() {
        assertFalse(NewTaskForm(title = "Fix login").canSubmit)              // no project
        assertFalse(NewTaskForm(title = " a ", projectId = "p").canSubmit)   // too short once trimmed
        assertEquals("At least 2 characters.", NewTaskForm(title = "a").titleError)
        assertNull(NewTaskForm(title = "").titleError)                       // no nagging before typing
        assertTrue(NewTaskForm(title = "Fix login", projectId = "p").canSubmit)
    }
}
