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
import androidx.compose.material.icons.outlined.Add
import androidx.compose.material.icons.outlined.Close
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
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
import androidx.compose.runtime.saveable.Saver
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
import com.jobshout.app.ui.isTab
import com.jobshout.app.ui.SectionHeader
import com.jobshout.app.ui.StatusPill
import com.jobshout.app.ui.SyncFooter
import com.jobshout.kit.api.Agent
import com.jobshout.kit.api.ApiError
import com.jobshout.kit.api.Dates
import com.jobshout.kit.api.Schedule
import com.jobshout.kit.domain.NewScheduleForm
import com.jobshout.kit.domain.Schedules
import kotlinx.coroutines.launch

/** Scheduled agent runs (iOS `SchedulesView`): pause, resume, and New schedule. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun SchedulesScreen(model: AppModel, nav: NavController) {
    val schedules = remember { Resource<List<Schedule>>() }
    var busy by remember { mutableStateOf<String?>(null) }
    var actionError by remember { mutableStateOf<String?>(null) }
    val scope = rememberCoroutineScope()
    suspend fun load() = schedules.load { model.api.schedules() }
    LaunchedEffect(Unit) { load() }

    fun setStatus(s: Schedule, status: String) = scope.launch {
        busy = s.id; actionError = null
        try {
            model.api.setScheduleStatus(s.id, status)
            load()
        } catch (e: Exception) {
            actionError = ApiError.from(e).message
        } finally {
            busy = null
        }
    }

    Column(Modifier.fillMaxSize()) {
        TopAppBar(
            title = { Text("Schedules") },
            navigationIcon = { if (!isTab(Routes.SCHEDULES)) IconButton({ nav.popBackStack() }) { Icon(Icons.AutoMirrored.Outlined.ArrowBack, "Back") } },
            actions = {
                IconButton({ nav.navigate(Routes.NEW_SCHEDULE) }, Modifier.testTag("create-schedule")) {
                    Icon(Icons.Outlined.Add, "New schedule")
                }
            },
        )
        ResourceView(schedules, ::load) { list ->
            Column(Modifier.fillMaxSize()) {
                actionError?.let { ErrorBanner(it) }
                PullToRefreshBox(schedules.isLoading, { scope.launch { load() } }) {
                    LazyColumn(Modifier.fillMaxSize()) {
                        items(list, key = { it.id }) { s ->
                            ScheduleRow(s, busy == s.id) { setStatus(s, it) }
                            HorizontalDivider(color = MaterialTheme.colorScheme.surfaceVariant)
                        }
                        if (list.isEmpty()) item {
                            EmptyState("No schedules", "Create one to run an agent on a timetable. Pause and resume any time.")
                        }
                        item { SyncFooter(model, schedules.loadedAt) }
                    }
                }
            }
        }
    }
}

@Composable
private fun ScheduleRow(s: Schedule, busy: Boolean, onStatus: (String) -> Unit) {
    Column(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 10.dp).testTag("schedule-row"),
        verticalArrangement = Arrangement.spacedBy(6.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Column(Modifier.weight(1f)) {
                Text(s.name, fontWeight = FontWeight.SemiBold)
                Text(Schedules.describe(s), style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
            StatusPill(s.status)
        }
        Row(verticalAlignment = Alignment.CenterVertically) {
            Schedules.toggle(s)?.let { (label, status) ->
                if (busy) CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 2.dp)
                else OutlinedButton({ onStatus(status) }, Modifier.testTag("schedule-toggle")) { Text(label) }
            }
            Spacer(Modifier.weight(1f))
            val next = Dates.parse(s.nextRunAt)
            val text = when {
                s.status == "active" && next != null -> "Next ${Dates.relative(next)}"
                s.runCount > 0 -> "Ran ${s.runCount} ${if (s.runCount == 1) "time" else "times"}"
                else -> null
            }
            text?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant) }
        }
    }
}

/** New schedule (iOS `CreateScheduleView`): an agent, a name, when, and what to tell it. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun NewScheduleScreen(model: AppModel, nav: NavController) {
    var agents by remember { mutableStateOf<List<Agent>?>(null) }
    var form by rememberSaveable(stateSaver = NewScheduleFormSaver) { mutableStateOf(NewScheduleForm()) }
    var loadError by remember { mutableStateOf<String?>(null) }
    var submitError by remember { mutableStateOf<String?>(null) }
    var sending by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()

    LaunchedEffect(Unit) {
        try {
            val list = model.api.agents()
            agents = list
            if (form.agentId == null) list.firstOrNull()?.let { form = form.copy(agentId = it.id, name = form.name.ifEmpty { "${it.name} schedule" }) }
        } catch (e: Exception) {
            loadError = ApiError.from(e).message
        }
    }

    fun create() = scope.launch {
        val agentId = form.agentId ?: return@launch
        sending = true; submitError = null
        try {
            model.api.createSchedule(form.name, agentId, form.prompt, form.preset)
            nav.popBackStack()
        } catch (e: Exception) {
            submitError = ApiError.from(e).message
        } finally {
            sending = false
        }
    }

    Column(Modifier.fillMaxSize().imePadding()) {
        TopAppBar(
            title = { Text("New schedule") },
            navigationIcon = { IconButton({ if (!sending) nav.popBackStack() }) { Icon(Icons.Outlined.Close, "Cancel") } },
            actions = {
                TextButton({ create() }, enabled = form.canSubmit && !sending, modifier = Modifier.testTag("create-schedule-submit")) {
                    Text("Create", fontWeight = FontWeight.Bold)
                }
            },
        )
        val list = agents
        when {
            loadError != null -> Column(Modifier.padding(24.dp)) {
                Text("Couldn't load your agents", style = MaterialTheme.typography.titleMedium)
                Text(loadError!!, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
            list == null -> Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) { CircularProgressIndicator() }
            list.isEmpty() -> EmptyState("No agents yet", "Add an agent on the web, then schedule it here.")
            else -> Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(bottom = 24.dp),
                verticalArrangement = Arrangement.spacedBy(8.dp)) {
                SectionHeader("Agent")
                Dropdown("Agent", list.map { it.name to it.id }, form.agentId.orEmpty(), { id ->
                    val old = list.firstOrNull { it.id == form.agentId }
                    val new = list.first { it.id == id }
                    // Keep a name the person typed; follow the agent while it's still our default.
                    val name = if (old != null && form.name == "${old.name} schedule") "${new.name} schedule" else form.name
                    form = form.copy(agentId = id, name = name)
                })
                SectionHeader("Schedule")
                Column(Modifier.padding(horizontal = 16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    OutlinedTextField(form.name, { form = form.copy(name = it) }, label = { Text("Name") }, singleLine = true,
                        modifier = Modifier.fillMaxWidth().testTag("schedule-name"))
                    Dropdown("When", Schedules.presets.map { it.label to it.id }, form.preset, { form = form.copy(preset = it) }, padded = false)
                    OutlinedTextField(form.prompt, { form = form.copy(prompt = it) },
                        label = { Text("What should the agent do?") }, minLines = 3, maxLines = 8,
                        modifier = Modifier.fillMaxWidth().testTag("schedule-prompt"))
                    Text("Times are the server's time zone.", style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
                submitError?.let { ErrorBanner(it) }
                if (sending) Row(Modifier.padding(16.dp), verticalAlignment = Alignment.CenterVertically) {
                    CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 2.dp); Spacer(Modifier.width(8.dp)); Text("Creating…")
                }
            }
        }
    }
}

private val NewScheduleFormSaver = Saver<NewScheduleForm, List<String?>>(
    save = { listOf(it.agentId, it.name, it.prompt, it.preset) },
    restore = { NewScheduleForm(it[0], it[1].orEmpty(), it[2].orEmpty(), it[3] ?: Schedules.DEFAULT_PRESET) },
)
