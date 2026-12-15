package com.jobshout.kit.domain

import com.jobshout.kit.api.Dates
import com.jobshout.kit.api.WorkTask

/** The task board's columns: `TaskStatus` in the spec, in the iOS/Mac order. */
object Board {
    data class Column(val status: String, val title: String)

    val columns = listOf(
        Column("backlog", "Backlog"),
        Column("todo", "To do"),
        Column("in_progress", "In progress"),
        Column("review", "Review"),
        Column("done", "Done"),
    )

    /** Every column, each newest first. A status the app doesn't know yet joins no column, as on iOS. */
    fun group(tasks: List<WorkTask>): List<Pair<Column, List<WorkTask>>> {
        val byStatus = tasks.sortedByDescending { Dates.parse(it.updatedAt) }.groupBy { it.status }
        return columns.map { it to byStatus[it.status].orEmpty() }
    }

    /** Where a card can move: every other column. */
    fun moves(task: WorkTask): List<Column> = columns.filter { it.status != task.status }
}

/** New task: a title of at least two characters (the spec's minLength) and a project. */
data class NewTaskForm(val title: String = "", val description: String = "", val projectId: String? = null) {
    val titleError: String?
        get() = if (title.isNotBlank() && title.trim().length < 2) "At least 2 characters." else null

    val canSubmit: Boolean
        get() = title.trim().length >= 2 && projectId != null
}
