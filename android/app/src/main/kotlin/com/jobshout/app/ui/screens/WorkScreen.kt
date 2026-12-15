package com.jobshout.app.ui.screens

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.ArrowBack
import androidx.compose.material.icons.outlined.ViewKanban
import androidx.compose.material3.Card
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.navigation.NavController
import com.jobshout.app.AppModel
import com.jobshout.app.ui.EmptyState
import com.jobshout.app.ui.Resource
import com.jobshout.app.ui.ResourceView
import com.jobshout.app.ui.Routes
import com.jobshout.app.ui.SectionHeader
import com.jobshout.app.ui.StatusPill
import com.jobshout.app.ui.SyncFooter
import com.jobshout.app.ui.revision
import com.jobshout.kit.api.Dates
import com.jobshout.kit.api.TaskRun
import com.jobshout.kit.api.WorkTask
import com.jobshout.kit.domain.StatusStyle
import com.jobshout.kit.live.LiveEvent
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import java.text.NumberFormat
import java.util.Currency
import java.util.Locale

private enum class WorkFilter(val label: String, val status: String?, val empty: String) {
    ACTIVE("Running", "in_progress", "Nothing running"),
    REVIEW("Review", "review", "Nothing to review"),
    DONE("Done", "done", "Nothing finished yet"),
    ALL("All", null, "No work yet"),
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun WorkScreen(model: AppModel, nav: NavController) {
    var filter by rememberSaveable { mutableStateOf(WorkFilter.ACTIVE) }
    val tasks = remember { Resource<List<WorkTask>>() }
    val scope = rememberCoroutineScope()
    suspend fun load() = tasks.load { model.api.tasks(filter.status).sortedByDescending { Dates.parse(it.updatedAt) } }
    LaunchedEffect(filter, revision(model, LiveEvent.Topic.WORK)) { load() }

    Column(Modifier.fillMaxSize()) {
        TopAppBar(
            title = { Text("Work") },
            actions = {
                IconButton({ nav.navigate(Routes.BOARD) }, Modifier.testTag("open-board")) {
                    Icon(Icons.Outlined.ViewKanban, "Board")
                }
            },
        )
        SingleChoiceSegmentedButtonRow(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 4.dp)) {
            WorkFilter.entries.forEachIndexed { i, f ->
                SegmentedButton(filter == f, { filter = f }, SegmentedButtonDefaults.itemShape(i, WorkFilter.entries.size)) { Text(f.label) }
            }
        }
        ResourceView(tasks, ::load) { list ->
            PullToRefreshBox(tasks.isLoading, { scope.launch { load() } }) {
                LazyColumn(Modifier.fillMaxSize()) {
                    items(list, key = { it.id }) { t -> TaskRow(t, Modifier.testTag("task-row")) { nav.navigate(Routes.task(t.id)) } }
                    if (list.isEmpty()) item { EmptyState(filter.empty, "Call an agent from the Agents tab.") }
                    item { SyncFooter(model, tasks.loadedAt) }
                }
            }
        }
    }
}

@Composable
fun TaskRow(task: WorkTask, modifier: Modifier = Modifier, onClick: () -> Unit) {
    Column(modifier.fillMaxWidth().clickable(onClick = onClick).padding(horizontal = 16.dp, vertical = 10.dp),
        verticalArrangement = Arrangement.spacedBy(6.dp)) {
        Text(task.title, fontWeight = FontWeight.SemiBold, maxLines = 2, overflow = TextOverflow.Ellipsis)
        Row(verticalAlignment = Alignment.CenterVertically) {
            StatusPill(task.lastRunStatus ?: task.status)
            Spacer(Modifier.weight(1f))
            Text(Dates.relative(Dates.parse(task.updatedAt)), style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun TaskDetailScreen(model: AppModel, nav: NavController, taskId: String) {
    val task = remember { Resource<WorkTask>() }
    val runs = remember { Resource<List<TaskRun>>() }
    val scope = rememberCoroutineScope()
    suspend fun load() {
        task.load { model.api.task(taskId) }
        runs.load { model.api.runs(taskId) }
    }
    LaunchedEffect(taskId, revision(model, LiveEvent.Topic.WORK)) { load() }
    // Live events are hints; while work is moving, poll too so progress never depends on the socket.
    LaunchedEffect(taskId) {
        while (isActive) {
            val inFlight = StatusStyle.isInFlight(task.value?.status) || runs.value.orEmpty().any { StatusStyle.isInFlight(it.status) }
            delay(if (inFlight) 4_000 else 30_000)
            load()
        }
    }

    Column(Modifier.fillMaxSize()) {
        TopAppBar(
            title = { Text("Task") },
            navigationIcon = { IconButton({ nav.popBackStack() }) { Icon(Icons.AutoMirrored.Outlined.ArrowBack, "Back") } },
        )
        ResourceView(task, ::load) { t ->
            PullToRefreshBox(task.isLoading, { scope.launch { load() } }) {
                LazyColumn(Modifier.fillMaxSize()) {
                    item {
                        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                            Text(t.title, style = MaterialTheme.typography.titleLarge, fontWeight = FontWeight.Bold)
                            StatusPill(t.status)
                            t.description?.takeIf { it.isNotBlank() }?.let { Text(it, color = MaterialTheme.colorScheme.onSurfaceVariant) }
                        }
                        SyncFooter(model, task.loadedAt)
                        SectionHeader("Runs")
                    }
                    val list = runs.value
                    when {
                        list == null -> item { CircularProgressIndicator(Modifier.padding(16.dp)) }
                        list.isEmpty() -> item { Text("No runs yet.", Modifier.padding(16.dp), color = MaterialTheme.colorScheme.onSurfaceVariant) }
                        else -> items(list, key = { it.id }) { run ->
                            RunCard(run) { id -> nav.navigate(Routes.approval(id)) }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun RunCard(run: TaskRun, openApproval: (String) -> Unit) {
    var expanded by remember { mutableStateOf(false) }
    Card(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 6.dp)) {
        Column(Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                StatusPill(run.status)
                Spacer(Modifier.weight(1f))
                run.latencyMs?.takeIf { it > 0 }?.let { ms ->
                    val s = ms / 1000
                    Text(if (s >= 60) "${s / 60}m ${s % 60}s" else "${s}s", style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
            }
            run.pendingApprovalId?.takeIf { run.status == "awaiting_approval" }?.let { id ->
                TextButton({ openApproval(id) }) { Text("Waiting on your approval: review it") }
            }
            run.errorMessage?.takeIf { it.isNotBlank() }?.let { Text(it, color = MaterialTheme.colorScheme.error) }
            run.output?.takeIf { it.isNotBlank() }?.let { out ->
                SelectionContainer { Text(out, maxLines = if (expanded) Int.MAX_VALUE else 6, overflow = TextOverflow.Ellipsis) }
                TextButton({ expanded = !expanded }) { Text(if (expanded) "Show less" else "Show all") }
            }
            run.totalTokens?.takeIf { it > 0 }?.let { tokens ->
                val cost = run.costUsd?.takeIf { it > 0 }?.let {
                    NumberFormat.getCurrencyInstance(Locale.US).apply {
                        currency = Currency.getInstance("USD"); minimumFractionDigits = 2; maximumFractionDigits = 4
                    }.format(it)
                }
                Text(
                    listOfNotNull("${NumberFormat.getIntegerInstance().format(tokens)} tokens", cost).joinToString(" · "),
                    style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
        }
    }
}
