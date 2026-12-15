package com.jobshout.app.ui.screens

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.ArrowBack
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.ListItem
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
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
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.navigation.NavController
import com.jobshout.app.AppModel
import com.jobshout.app.MainActivity
import com.jobshout.app.platform.BiometricGate
import com.jobshout.app.ui.EmptyState
import com.jobshout.app.ui.ErrorBanner
import com.jobshout.app.ui.LabeledValue
import com.jobshout.app.ui.Resource
import com.jobshout.app.ui.ResourceView
import com.jobshout.app.ui.Routes
import com.jobshout.app.ui.isTab
import com.jobshout.app.ui.SectionHeader
import com.jobshout.app.ui.StatusPill
import com.jobshout.app.ui.SyncFooter
import com.jobshout.app.ui.revision
import com.jobshout.kit.api.Agent
import com.jobshout.kit.api.ApiError
import com.jobshout.kit.api.Approval
import com.jobshout.kit.api.Dates
import com.jobshout.kit.domain.ToolInput
import com.jobshout.kit.domain.ToolName
import com.jobshout.kit.live.LiveEvent
import kotlinx.coroutines.launch
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.time.format.FormatStyle

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun ApprovalsScreen(model: AppModel, nav: NavController) {
    val approvals = remember { Resource<List<Approval>>() }
    var names by remember { mutableStateOf<Map<String, String>>(emptyMap()) }
    val scope = rememberCoroutineScope()
    suspend fun load() {
        approvals.load { model.api.approvals("pending") }
        names = model.api.agentNames()
        model.refreshApprovalCount()
    }
    LaunchedEffect(revision(model, LiveEvent.Topic.APPROVALS)) { load() }

    Column(Modifier.fillMaxSize()) {
        TopAppBar(
            title = { Text("Approvals") },
            navigationIcon = { if (!isTab(Routes.APPROVALS)) IconButton({ nav.popBackStack() }) { Icon(Icons.AutoMirrored.Outlined.ArrowBack, "Back") } },
        )
        ResourceView(approvals, ::load) { list ->
            PullToRefreshBox(approvals.isLoading, { scope.launch { load() } }) {
                LazyColumn(Modifier.fillMaxSize()) {
                    items(list, key = { it.id }) { a ->
                        ListItem(
                            modifier = Modifier.clickable { nav.navigate(Routes.approval(a.id)) },
                            headlineContent = { Text(ToolName.display(a.toolName), fontWeight = FontWeight.SemiBold) },
                            supportingContent = {
                                Text("${names[a.agentId] ?: "Agent"} · ${Dates.relative(Dates.parse(a.requestedAt))}")
                            },
                        )
                    }
                    if (list.isEmpty()) item {
                        EmptyState("Nothing waiting on you", "When an agent needs a decision, it appears here.")
                    }
                    item { SyncFooter(model, approvals.loadedAt) }
                }
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun ApprovalDetailScreen(model: AppModel, nav: NavController, approvalId: String, activity: MainActivity) {
    val approval = remember { Resource<Approval>() }
    var agent by remember { mutableStateOf<Agent?>(null) }
    var rejecting by remember { mutableStateOf(false) }
    var reason by remember { mutableStateOf("") }
    var deciding by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    val scope = rememberCoroutineScope()

    suspend fun load() {
        approval.load { model.api.approval(approvalId) }
        approval.value?.agentId?.let { id -> agent = runCatching { model.api.agent(id) }.getOrNull() }
    }
    LaunchedEffect(approvalId) { load() }

    fun decide(approve: Boolean) = scope.launch {
        val tool = ToolName.display(approval.value?.toolName ?: "this action")
        // Approving an agent's action asks for the screen lock first, as on iOS.
        if (approve && !BiometricGate.confirm(activity, "Approve $tool")) return@launch
        deciding = true; error = null
        try {
            model.api.decide(approvalId, approve, if (approve) null else reason)
            model.refreshApprovalCount()
            nav.popBackStack()
        } catch (e: Exception) {
            error = ApiError.from(e).message
        } finally {
            deciding = false
        }
    }

    Column(Modifier.fillMaxSize()) {
        TopAppBar(
            title = { Text("Approval") },
            navigationIcon = { IconButton({ nav.popBackStack() }) { Icon(Icons.AutoMirrored.Outlined.ArrowBack, "Back") } },
        )
        ResourceView(approval, ::load) { a ->
            Column(Modifier.fillMaxSize()) {
                Column(Modifier.weight(1f).verticalScroll(rememberScrollState())) {
                    Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        Text("${agent?.name ?: "An agent"} wants to", color = MaterialTheme.colorScheme.onSurfaceVariant)
                        Text(ToolName.display(a.toolName), style = MaterialTheme.typography.headlineSmall, fontWeight = FontWeight.Bold)
                        StatusPill(a.status)
                    }
                    Dates.parse(a.requestedAt)?.let {
                        LabeledValue("Requested", DateTimeFormatter.ofLocalizedDateTime(FormatStyle.MEDIUM, FormatStyle.SHORT)
                            .withZone(ZoneId.systemDefault()).format(it))
                    }
                    agent?.let { LabeledValue("Agent", it.name) }
                    LabeledValue("Tool", a.toolName)
                    ToolInput.pretty(a.toolInput)?.let { input ->
                        SectionHeader("What it will send")
                        Surface(color = MaterialTheme.colorScheme.surfaceContainer, modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp)) {
                            SelectionContainer {
                                Text(input, Modifier.padding(12.dp), fontFamily = FontFamily.Monospace, style = MaterialTheme.typography.bodySmall)
                            }
                        }
                    }
                    a.reason?.takeIf { it.isNotBlank() }?.let { SectionHeader("Reason"); Text(it, Modifier.padding(horizontal = 16.dp)) }
                    error?.let { ErrorBanner(it) }
                    SyncFooter(model, approval.loadedAt)
                }
                if (a.status == "pending") {
                    Surface(tonalElevation = 3.dp) {
                        Row(Modifier.fillMaxWidth().padding(16.dp), horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                            OutlinedButton({ rejecting = true }, Modifier.weight(1f).height(48.dp), enabled = !deciding,
                                colors = ButtonDefaults.outlinedButtonColors(contentColor = MaterialTheme.colorScheme.error)) { Text("Reject") }
                            Button({ decide(true) }, Modifier.weight(1f).height(48.dp), enabled = !deciding) {
                                Text("Approve", fontWeight = FontWeight.Bold)
                            }
                        }
                    }
                }
            }
        }
    }

    if (rejecting) {
        AlertDialog(
            onDismissRequest = { rejecting = false },
            title = { Text("Reject this action?") },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text("The agent is told it was rejected and why.")
                    OutlinedTextField(reason, { reason = it }, label = { Text("Reason (optional)") })
                }
            },
            confirmButton = {
                TextButton({ rejecting = false; decide(false) }) { Text("Reject", color = MaterialTheme.colorScheme.error) }
            },
            dismissButton = { TextButton({ rejecting = false }) { Text("Cancel") } },
        )
    }
}
