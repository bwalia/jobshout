package com.jobshout.app.ui.screens

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.ArrowBack
import androidx.compose.material.icons.outlined.Close
import androidx.compose.material.icons.outlined.CreateNewFolder
import androidx.compose.material.icons.outlined.SwapHoriz
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.PrimaryScrollableTabRow
import androidx.compose.material3.Tab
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
import androidx.compose.ui.unit.dp
import androidx.navigation.NavController
import com.jobshout.app.AppModel
import com.jobshout.app.ui.EmptyState
import com.jobshout.app.ui.ErrorBanner
import com.jobshout.app.ui.Resource
import com.jobshout.app.ui.ResourceView
import com.jobshout.app.ui.Routes
import com.jobshout.app.ui.SectionHeader
import com.jobshout.app.ui.SyncFooter
import com.jobshout.app.ui.revision
import com.jobshout.kit.api.Agent
import com.jobshout.kit.api.ApiError
import com.jobshout.kit.api.Project
import com.jobshout.kit.api.WorkTask
import com.jobshout.kit.domain.Board
import com.jobshout.kit.domain.NewTaskForm
import com.jobshout.kit.live.LiveEvent
import kotlinx.coroutines.launch

/**
 * The task board (Mac `TaskBoardView`), shaped for a phone: one column at a time
 * behind tabs with counts, and "Move to…" on each card in place of drag and drop.
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun TaskBoardScreen(model: AppModel, nav: NavController) {
    val tasks = remember { Resource<List<WorkTask>>() }
    var column by rememberSaveable { mutableStateOf(Board.columns.first().status) }
    var moving by remember { mutableStateOf<String?>(null) }
    var moveError by remember { mutableStateOf<String?>(null) }
    val scope = rememberCoroutineScope()
    suspend fun load() = tasks.load { model.api.tasks(perPage = 100) }
    LaunchedEffect(revision(model, LiveEvent.Topic.WORK)) { load() }

    fun move(task: WorkTask, to: Board.Column) = scope.launch {
        moving = task.id; moveError = null
        try {
            model.api.transitionTask(task.id, to.status)
            load()
        } catch (e: Exception) {
            moveError = ApiError.from(e).message
        } finally {
            moving = null
        }
    }

    Column(Modifier.fillMaxSize()) {
        TopAppBar(
            title = { Text("Board") },
            navigationIcon = { IconButton({ nav.popBackStack() }) { Icon(Icons.AutoMirrored.Outlined.ArrowBack, "Back") } },
        )
        ResourceView(tasks, ::load) { list ->
            val grouped = Board.group(list)
            val index = Board.columns.indexOfFirst { it.status == column }.coerceAtLeast(0)
            Column(Modifier.fillMaxSize()) {
                PrimaryScrollableTabRow(selectedTabIndex = index, edgePadding = 8.dp) {
                    grouped.forEach { (col, cards) ->
                        Tab(col.status == column, { column = col.status }, Modifier.testTag("board-col-${col.status}"),
                            text = { Text("${col.title} · ${cards.size}") },
                            unselectedContentColor = MaterialTheme.colorScheme.onSurfaceVariant)
                    }
                }
                moveError?.let { ErrorBanner(it) }
                val cards = grouped[index].second
                PullToRefreshBox(tasks.isLoading, { scope.launch { load() } }) {
                    LazyColumn(Modifier.fillMaxSize()) {
                        items(cards, key = { it.id }) { t ->
                            Row(verticalAlignment = Alignment.CenterVertically) {
                                TaskRow(t, Modifier.weight(1f).testTag("board-card")) { nav.navigate(Routes.task(t.id)) }
                                MoveMenu(t, busy = moving == t.id) { move(t, it) }
                            }
                            HorizontalDivider(color = MaterialTheme.colorScheme.surfaceVariant)
                        }
                        if (cards.isEmpty()) item { EmptyState("Nothing in ${grouped[index].first.title}") }
                        item { SyncFooter(model, tasks.loadedAt) }
                    }
                }
            }
        }
    }
}

@Composable
private fun MoveMenu(task: WorkTask, busy: Boolean, onMove: (Board.Column) -> Unit) {
    var open by remember { mutableStateOf(false) }
    Box(Modifier.padding(end = 4.dp)) {
        if (busy) CircularProgressIndicator(Modifier.padding(12.dp).size(20.dp), strokeWidth = 2.dp)
        else IconButton({ open = true }, Modifier.testTag("board-move")) { Icon(Icons.Outlined.SwapHoriz, "Move ${task.title}") }
        DropdownMenu(open, { open = false }) {
            Text("Move to", Modifier.padding(horizontal = 16.dp, vertical = 6.dp),
                style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
            Board.moves(task).forEach { col ->
                DropdownMenuItem({ Text(col.title) }, { open = false; onMove(col) }, Modifier.testTag("move-${col.status}"))
            }
        }
    }
}

/** A board task assigned to an agent, without starting a run (iOS `NewTaskView`). It lands in Backlog. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun NewTaskScreen(model: AppModel, nav: NavController, agentId: String) {
    var agent by remember { mutableStateOf<Agent?>(null) }
    var projects by remember { mutableStateOf<List<Project>?>(null) }
    var form by rememberSaveable(stateSaver = NewTaskFormSaver) { mutableStateOf(NewTaskForm()) }
    var loadError by remember { mutableStateOf<String?>(null) }
    var submitError by remember { mutableStateOf<String?>(null) }
    var sending by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()

    LaunchedEffect(agentId) {
        try {
            agent = runCatching { model.api.agent(agentId) }.getOrNull()
            val list = model.api.projects()
            projects = list
            if (form.projectId == null || list.none { it.id == form.projectId }) form = form.copy(projectId = list.firstOrNull()?.id)
        } catch (e: Exception) {
            loadError = ApiError.from(e).message
        }
    }

    fun create() = scope.launch {
        val projectId = form.projectId ?: return@launch
        sending = true; submitError = null
        try {
            val task = model.api.createTask(projectId, form.title, form.description, agentId)
            nav.popBackStack()
            nav.navigate(Routes.task(task.id))
        } catch (e: Exception) {
            submitError = ApiError.from(e).message
        } finally {
            sending = false
        }
    }

    Column(Modifier.fillMaxSize().imePadding()) {
        TopAppBar(
            title = { Text("New task") },
            navigationIcon = { IconButton({ if (!sending) nav.popBackStack() }) { Icon(Icons.Outlined.Close, "Cancel") } },
            actions = {
                TextButton({ create() }, enabled = form.canSubmit && !sending, modifier = Modifier.testTag("create-task")) {
                    Text("Create", fontWeight = FontWeight.Bold)
                }
            },
        )
        val list = projects
        when {
            loadError != null -> Column(Modifier.padding(24.dp)) {
                Text("Couldn't load your projects", style = MaterialTheme.typography.titleMedium)
                Text(loadError!!, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
            list == null -> Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) { CircularProgressIndicator() }
            else -> Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(bottom = 24.dp)) {
                agent?.let {
                    Text("For ${it.name}. It goes in Backlog; run it from the task when you're ready.",
                        Modifier.padding(16.dp), color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
                if (list.size > 1) {
                    SectionHeader("Project")
                    Dropdown("Project", list.map { it.name to it.id }, form.projectId.orEmpty(), { form = form.copy(projectId = it) })
                } else if (list.isEmpty()) {
                    TextButton({
                        scope.launch {
                            try {
                                val p = model.api.createProject("My work")
                                projects = listOf(p); form = form.copy(projectId = p.id)
                            } catch (e: Exception) { submitError = ApiError.from(e).message }
                        }
                    }, Modifier.padding(horizontal = 8.dp)) {
                        Icon(Icons.Outlined.CreateNewFolder, null); Spacer(Modifier.width(6.dp)); Text("Create a project for this work")
                    }
                }
                SectionHeader("Task")
                Column(Modifier.padding(horizontal = 16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    OutlinedTextField(form.title, { form = form.copy(title = it) },
                        label = { Text("Title") }, singleLine = true,
                        isError = form.titleError != null,
                        supportingText = form.titleError?.let { e -> { Text(e) } },
                        modifier = Modifier.fillMaxWidth().testTag("task-title"))
                    OutlinedTextField(form.description, { form = form.copy(description = it) },
                        label = { Text("Description") }, minLines = 3, maxLines = 8,
                        modifier = Modifier.fillMaxWidth().testTag("task-description"))
                }
                submitError?.let { ErrorBanner(it) }
                if (sending) Row(Modifier.padding(16.dp), verticalAlignment = Alignment.CenterVertically) {
                    CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 2.dp); Spacer(Modifier.width(8.dp)); Text("Creating…")
                }
            }
        }
    }
}

/** Keeps a half-typed task across rotation. */
private val NewTaskFormSaver = androidx.compose.runtime.saveable.Saver<NewTaskForm, List<String?>>(
    save = { listOf(it.title, it.description, it.projectId) },
    restore = { NewTaskForm(it[0].orEmpty(), it[1].orEmpty(), it[2]) },
)
