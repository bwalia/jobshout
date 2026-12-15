package com.jobshout.app.ui.screens

import android.content.Intent
import android.net.Uri
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.ArrowBack
import androidx.compose.material.icons.automirrored.outlined.Chat
import androidx.compose.material.icons.outlined.Description
import androidx.compose.material.icons.outlined.OpenInBrowser
import androidx.compose.material.icons.outlined.AddTask
import androidx.compose.material.icons.outlined.PlayArrow
import androidx.compose.material.icons.outlined.Search
import androidx.compose.material3.Button
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.ListItem
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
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
import com.jobshout.app.MainActivity
import com.jobshout.app.ui.AgentAvatar
import com.jobshout.app.ui.EmptyState
import com.jobshout.app.ui.LabeledValue
import com.jobshout.app.ui.Resource
import com.jobshout.app.ui.ResourceView
import com.jobshout.app.ui.Routes
import com.jobshout.app.ui.SectionHeader
import com.jobshout.app.ui.StatusPill
import com.jobshout.app.ui.revision
import com.jobshout.kit.api.Agent
import com.jobshout.kit.api.ApiError
import com.jobshout.kit.api.KnowledgeFile
import com.jobshout.kit.api.Skill
import com.jobshout.kit.domain.AgentWebWorkspace
import com.jobshout.kit.live.LiveEvent
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.launch

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun AgentsScreen(model: AppModel, nav: NavController) {
    val agents = remember { Resource<List<Agent>>() }
    var search by rememberSaveable { mutableStateOf("") }
    val scope = rememberCoroutineScope()
    suspend fun load() = agents.load { model.api.agents() }
    LaunchedEffect(revision(model, LiveEvent.Topic.AGENTS)) { load() }

    Column(Modifier.fillMaxSize()) {
        TopAppBar(title = { Text("Agents") })
        OutlinedTextField(
            search, { search = it },
            placeholder = { Text("Name, role or skill") },
            leadingIcon = { Icon(Icons.Outlined.Search, null) },
            singleLine = true,
            modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 4.dp),
        )
        ResourceView(agents, ::load) { list ->
            val q = search.trim()
            val shown = if (q.isEmpty()) list else list.filter {
                it.name.contains(q, true) || it.role.contains(q, true) || it.description.orEmpty().contains(q, true)
            }
            PullToRefreshBox(agents.isLoading, { scope.launch { load() } }) {
                LazyColumn(Modifier.fillMaxSize()) {
                    items(shown, key = { it.id }) { agent ->
                        AgentRow(agent, Modifier.testTag("agent-row").clickable { nav.navigate(Routes.agent(agent.id)) })
                    }
                    if (shown.isEmpty()) item { EmptyState(if (q.isEmpty()) "No agents yet" else "No results for “$q”") }
                }
            }
        }
    }
}

@Composable
fun AgentRow(agent: Agent, modifier: Modifier = Modifier) {
    ListItem(
        modifier = modifier,
        leadingContent = { AgentAvatar(agent.name) },
        headlineContent = { Text(agent.name, fontWeight = FontWeight.SemiBold) },
        supportingContent = { Text(agent.role, maxLines = 1, overflow = TextOverflow.Ellipsis) },
        trailingContent = { StatusPill(agent.status) },
    )
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun AgentDetailScreen(model: AppModel, nav: NavController, agentId: String, activity: MainActivity) {
    val agent = remember { Resource<Agent>() }
    var knowledge by remember { mutableStateOf<List<KnowledgeFile>>(emptyList()) }
    var skills by remember { mutableStateOf<List<Skill>>(emptyList()) }
    var extrasError by remember { mutableStateOf<String?>(null) }

    suspend fun load() {
        agent.load { model.api.agent(agentId) }
        extrasError = null
        try {
            coroutineScope {
                val k = async { model.api.knowledge(agentId) }
                val s = async { model.api.skills(agentId) }
                knowledge = k.await(); skills = s.await()
            }
        } catch (e: Exception) {
            extrasError = ApiError.from(e).message; knowledge = emptyList(); skills = emptyList()
        }
    }
    LaunchedEffect(agentId) { load() }

    val scope = rememberCoroutineScope()
    var asking by remember { mutableStateOf(false) }
    var askError by remember { mutableStateOf<String?>(null) }
    fun askInChat(a: Agent) = scope.launch {
        asking = true; askError = null
        try {
            val s = model.api.startChatSession(a.id)
            nav.navigate(Routes.chat(s.id, a.name))
        } catch (e: kotlinx.coroutines.CancellationException) {
            throw e
        } catch (e: Throwable) {
            askError = ApiError.from(e).message
        } finally {
            asking = false
        }
    }

    Column(Modifier.fillMaxSize()) {
        TopAppBar(
            title = { Text("Agent") },
            navigationIcon = { IconButton({ nav.popBackStack() }) { Icon(Icons.AutoMirrored.Outlined.ArrowBack, "Back") } },
        )
        ResourceView(agent, ::load) { a ->
            LazyColumn(Modifier.fillMaxSize()) {
                item {
                    Row(Modifier.padding(16.dp), verticalAlignment = Alignment.CenterVertically) {
                        AgentAvatar(a.name, 56.dp)
                        Spacer(Modifier.width(14.dp))
                        Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                            Text(a.name, style = MaterialTheme.typography.titleLarge, fontWeight = FontWeight.Bold)
                            Text(a.role, color = MaterialTheme.colorScheme.onSurfaceVariant)
                            StatusPill(a.status)
                        }
                    }
                    a.description?.takeIf { it.isNotBlank() }?.let { Text(it, Modifier.padding(horizontal = 16.dp)) }
                    Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        Button(
                            { nav.navigate(Routes.runAgent(a.id)) },
                            Modifier.fillMaxWidth().height(48.dp).testTag("run-agent"),
                        ) {
                            Icon(Icons.Outlined.PlayArrow, null); Spacer(Modifier.width(6.dp)); Text("Run", fontWeight = FontWeight.SemiBold)
                        }
                        OutlinedButton(
                            { nav.navigate(Routes.newTask(a.id)) },
                            Modifier.fillMaxWidth().testTag("new-task"),
                        ) {
                            Icon(Icons.Outlined.AddTask, null); Spacer(Modifier.width(6.dp)); Text("New task")
                        }
                        OutlinedButton(
                            { askInChat(a) },
                            Modifier.fillMaxWidth().testTag("ask-in-chat"),
                            enabled = !asking,
                        ) {
                            Icon(Icons.AutoMirrored.Outlined.Chat, null); Spacer(Modifier.width(6.dp)); Text(if (asking) "Opening chat…" else "Ask in chat")
                        }
                        askError?.let { Text(it, color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodySmall) }
                        if (AgentWebWorkspace.hasWebClient(a.builtin)) {
                            OutlinedButton(
                                {
                                    activity.startActivity(Intent(Intent.ACTION_VIEW,
                                        Uri.parse(model.environment.agentWorkspaceUrl(a.id).toString())))
                                },
                                Modifier.fillMaxWidth().testTag("open-workspace-web"),
                            ) {
                                Icon(Icons.Outlined.OpenInBrowser, null); Spacer(Modifier.width(6.dp)); Text("Open workspace on web")
                            }
                        }
                        Text(
                            if (AgentWebWorkspace.hasWebClient(a.builtin))
                                "Run starts work on JobShout. Specialist results live in the web Workspace; open it from here when you need the full console."
                            else "The agent runs on JobShout, not on this phone. Anything that needs approval comes back to you first.",
                            style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    }
                    SectionHeader("Model")
                    LabeledValue("Engine", a.engineType)
                    LabeledValue("Model", a.modelName ?: "Default")
                    a.builtin?.let { LabeledValue("Specialist", it) }
                    a.performanceScore?.takeIf { it != 0.0 }?.let { LabeledValue("Score", "%.0f".format(it)) }
                    if (knowledge.isNotEmpty() || skills.isNotEmpty() || extrasError != null) {
                        SectionHeader("Knowledge & skills")
                        extrasError?.let { Text(it, Modifier.padding(horizontal = 16.dp), color = MaterialTheme.colorScheme.onSurfaceVariant) }
                    }
                }
                items(knowledge, key = { "k" + it.id }) { f ->
                    ListItem(leadingContent = { Icon(Icons.Outlined.Description, null) }, headlineContent = { Text(f.filename) })
                }
                items(skills, key = { "s" + it.id }) { s ->
                    ListItem(headlineContent = { Text(s.name) }, supportingContent = { Text(s.slug) })
                }
                item { HorizontalDivider(Modifier.padding(top = 16.dp), color = MaterialTheme.colorScheme.surface) }
            }
        }
    }
}
