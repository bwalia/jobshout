package com.jobshout.app.ui.screens

import androidx.compose.foundation.clickable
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
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.ArrowDropDown
import androidx.compose.material.icons.outlined.Close
import androidx.compose.material.icons.outlined.CreateNewFolder
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import androidx.navigation.NavController
import com.jobshout.app.AppModel
import com.jobshout.app.ui.ErrorBanner
import com.jobshout.app.ui.Routes
import com.jobshout.app.ui.SectionHeader
import com.jobshout.kit.api.Agent
import com.jobshout.kit.api.AgentSchemaField
import com.jobshout.kit.api.ApiError
import com.jobshout.kit.api.Project
import com.jobshout.kit.domain.FieldKind
import com.jobshout.kit.domain.LaunchForm
import com.jobshout.kit.domain.kind
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.launch

/** The schema-driven launch form. Every agent gets this screen; the fields come from the server. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun CallAgentScreen(model: AppModel, nav: NavController, agentId: String) {
    var agent by remember { mutableStateOf<Agent?>(null) }
    var form by remember { mutableStateOf<LaunchForm?>(null) }
    var projects by remember { mutableStateOf<List<Project>>(emptyList()) }
    var projectId by remember { mutableStateOf<String?>(null) }
    var loadError by remember { mutableStateOf<String?>(null) }
    var submitError by remember { mutableStateOf<String?>(null) }
    var sending by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()

    LaunchedEffect(agentId) {
        try {
            val a = model.api.agent(agentId)
            agent = a
            coroutineScope {
                val schema = async { model.api.launchSchema(a) }
                val p = async { model.api.projects() }
                projects = p.await()
                projectId = projects.firstOrNull()?.id
                form = LaunchForm(schema.await())
            }
        } catch (e: Exception) {
            loadError = ApiError.from(e).message
        }
    }

    fun run() = scope.launch {
        val f = form ?: return@launch
        val values = f.submission()
        if (values == null) { form = f.copy(showErrors = true); return@launch }
        sending = true; submitError = null
        try {
            val result = model.api.launch(agentId, projectId, values)
            val taskId = result.task?.id
            nav.popBackStack()
            if (taskId != null) nav.navigate(Routes.task(taskId))
        } catch (e: Exception) {
            submitError = ApiError.from(e).message
        } finally {
            sending = false
        }
    }

    Column(Modifier.fillMaxSize().imePadding()) {
        TopAppBar(
            title = { Text("Run ${agent?.name ?: ""}".trim()) },
            navigationIcon = { IconButton({ if (!sending) nav.popBackStack() }) { Icon(Icons.Outlined.Close, "Cancel") } },
            actions = {
                TextButton(
                    { run() },
                    enabled = form != null && projectId != null && !sending,
                    modifier = Modifier.testTag("run-now"),
                ) { Text("Run now", fontWeight = FontWeight.Bold) }
            },
        )
        val f = form
        when {
            f != null -> Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(bottom = 24.dp)) {
                f.schema.hint?.takeIf { it.isNotBlank() }?.let {
                    Text(it, Modifier.padding(16.dp), color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
                if (projects.size > 1) {
                    SectionHeader("Project")
                    Dropdown(
                        label = "Project",
                        options = projects.map { it.name to it.id },
                        selected = projectId.orEmpty(),
                        onSelect = { projectId = it },
                    )
                } else if (projects.isEmpty()) {
                    TextButton({
                        scope.launch {
                            try {
                                val p = model.api.createProject("My work")
                                projects = listOf(p); projectId = p.id
                            } catch (e: Exception) { submitError = ApiError.from(e).message }
                        }
                    }, Modifier.padding(horizontal = 8.dp)) {
                        Icon(Icons.Outlined.CreateNewFolder, null); Spacer(Modifier.width(6.dp)); Text("Create a project for this work")
                    }
                    Text(
                        "Agent work is filed under a project. This creates one called “My work”; rename it on the web any time.",
                        Modifier.padding(horizontal = 16.dp), style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
                val errors = if (f.showErrors) f.fieldErrors() else emptyMap()
                f.groups().forEach { (title, fields) ->
                    if (title.isNotEmpty()) SectionHeader(title)
                    fields.forEach { field ->
                        SchemaField(field, f.value(field.key), errors[field.key]) { form = form?.with(field.key, it) }
                    }
                }
                if (f.showErrors) f.groupErrors().forEach { ErrorBanner(it) }
                submitError?.let { ErrorBanner(it) }
                if (sending) Row(Modifier.padding(16.dp), verticalAlignment = Alignment.CenterVertically) {
                    CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 2.dp); Spacer(Modifier.width(8.dp)); Text("Starting…")
                }
            }
            loadError != null -> Column(Modifier.padding(24.dp)) {
                Text("Couldn't load the form", style = MaterialTheme.typography.titleMedium)
                Text(loadError!!, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
            else -> Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) { CircularProgressIndicator() }
        }
    }
}

@Composable
private fun SchemaField(field: AgentSchemaField, value: String, error: String?, onChange: (String) -> Unit) {
    val label = if (field.required) "${field.label} *" else field.label
    Column(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 6.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
        when (field.kind) {
            FieldKind.CHECKBOX -> Row(verticalAlignment = Alignment.CenterVertically) {
                Text(field.label, Modifier.weight(1f))
                Switch(value == "true", { onChange(if (it) "true" else "false") })
            }
            FieldKind.SELECT -> Dropdown(
                label = label,
                options = (if (field.required) emptyList() else listOf("None" to "")) +
                    field.options.orEmpty().map { it.label to it.value },
                selected = value,
                onSelect = onChange,
                padded = false,
            )
            else -> OutlinedTextField(
                value, onChange,
                label = { Text(label) },
                placeholder = (field.placeholder ?: if (field.kind == FieldKind.TAGS) "Comma-separated" else null)
                    ?.let { hint -> { Text(hint) } },
                singleLine = field.kind != FieldKind.TEXTAREA,
                minLines = if (field.kind == FieldKind.TEXTAREA) 3 else 1,
                maxLines = if (field.kind == FieldKind.TEXTAREA) 8 else 1,
                isError = error != null,
                keyboardOptions = if (field.kind == FieldKind.NUMBER) KeyboardOptions(keyboardType = KeyboardType.Number) else KeyboardOptions.Default,
                modifier = Modifier.fillMaxWidth(),
            )
        }
        field.help?.takeIf { it.isNotBlank() }?.let {
            Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
        error?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error) }
    }
}

/** A read-only field that opens a menu: selects and the project picker. */
@Composable
internal fun Dropdown(
    label: String,
    options: List<Pair<String, String>>,
    selected: String,
    onSelect: (String) -> Unit,
    padded: Boolean = true,
) {
    var open by remember { mutableStateOf(false) }
    Box(if (padded) Modifier.padding(horizontal = 16.dp) else Modifier) {
        OutlinedTextField(
            options.firstOrNull { it.second == selected }?.first.orEmpty(), {},
            readOnly = true,
            label = { Text(label) },
            trailingIcon = { Icon(Icons.Outlined.ArrowDropDown, null) },
            modifier = Modifier.fillMaxWidth(),
        )
        // Covers the field so a tap anywhere opens the menu. It also hides the field
        // from TalkBack, so it says what the field is and holds.
        val shown = options.firstOrNull { it.second == selected }?.first.orEmpty()
        Box(Modifier.matchParentSize().clickable { open = true }.semantics {
            contentDescription = if (shown.isEmpty()) label else "$label: $shown"
            role = Role.DropdownList
        })
        DropdownMenu(expanded = open, onDismissRequest = { open = false }) {
            options.forEach { (text, v) ->
                DropdownMenuItem(text = { Text(text) }, onClick = { onSelect(v); open = false })
            }
        }
    }
}
