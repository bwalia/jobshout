package com.jobshout.app.ui.screens

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material.icons.Icons
import androidx.compose.material3.IconButton
import androidx.compose.material.icons.automirrored.outlined.ArrowBack
import androidx.compose.material.icons.outlined.Computer
import androidx.compose.material.icons.outlined.Notifications
import androidx.compose.material.icons.outlined.PhoneAndroid
import androidx.compose.material.icons.outlined.PhoneIphone
import androidx.compose.material.icons.outlined.Watch
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.ListItem
import androidx.compose.material3.MaterialTheme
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
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import com.jobshout.app.AppModel
import com.jobshout.app.ui.AgentAvatar
import com.jobshout.app.ui.ErrorBanner
import com.jobshout.app.ui.LabeledValue
import com.jobshout.app.ui.Resource
import com.jobshout.app.ui.SectionHeader
import com.jobshout.kit.api.ApiError
import com.jobshout.kit.api.Dates
import com.jobshout.kit.api.Device
import com.jobshout.kit.api.User
import kotlinx.coroutines.launch

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun MeScreen(model: AppModel, onBack: (() -> Unit)?) {
    val me = remember { Resource<User>() }
    val devices = remember { Resource<List<Device>>() }
    var error by remember { mutableStateOf<String?>(null) }
    var confirmEverywhere by remember { mutableStateOf(false) }
    var revokeTarget by remember { mutableStateOf<Device?>(null) }
    val scope = rememberCoroutineScope()

    suspend fun load() {
        me.load { model.api.me() }
        devices.load { model.api.devices() }
    }
    LaunchedEffect(Unit) { load() }

    Column(Modifier.fillMaxSize()) {
        TopAppBar(
            title = { Text("Me") },
            navigationIcon = { onBack?.let { IconButton(it) { Icon(Icons.AutoMirrored.Outlined.ArrowBack, "Back") } } },
        )
        LazyColumn(Modifier.fillMaxSize()) {
            item {
                val u = me.value
                if (u != null) Row(Modifier.padding(16.dp), verticalAlignment = Alignment.CenterVertically) {
                    AgentAvatar(u.fullName.ifBlank { u.email }, 52.dp)
                    Spacer(Modifier.width(14.dp))
                    Column {
                        Text(u.fullName, fontWeight = FontWeight.SemiBold)
                        Text(u.email, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    }
                } else CircularProgressIndicator(Modifier.padding(16.dp))
                SectionHeader("Signed-in devices")
            }
            items(devices.value.orEmpty(), key = { it.id }) { d ->
                val isThis = d.id == model.deviceId
                ListItem(
                    leadingContent = { Icon(platformIcon(d.platform), null) },
                    headlineContent = {
                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            Text(d.name.ifBlank { "Phone" })
                            if (isThis) Text("This device", color = MaterialTheme.colorScheme.primary, fontWeight = FontWeight.Bold,
                                style = MaterialTheme.typography.labelMedium)
                        }
                    },
                    supportingContent = { Text("Version ${d.appVersion} · active ${Dates.relative(Dates.parse(d.lastSeenAt))}") },
                    trailingContent = {
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            if (d.hasPush) Icon(Icons.Outlined.Notifications, "Notifications on")
                            if (!isThis) TextButton({ revokeTarget = d }) { Text("Sign out") }
                        }
                    },
                )
            }
            item {
                Text("Signing a device out removes its notifications too.", Modifier.padding(horizontal = 16.dp),
                    style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                error?.let { ErrorBanner(it) }
                SectionHeader("Server")
                LabeledValue("Environment", model.environment.displayName)
                LabeledValue("Server", model.environment.host)
                Spacer(Modifier.width(8.dp))
                TextButton({ scope.launch { model.signOut() } }, Modifier.padding(horizontal = 8.dp)) { Text("Sign out") }
                TextButton({ confirmEverywhere = true }, Modifier.padding(horizontal = 8.dp)) {
                    Text("Sign out on all devices", color = MaterialTheme.colorScheme.error)
                }
            }
        }
    }

    if (confirmEverywhere) AlertDialog(
        onDismissRequest = { confirmEverywhere = false },
        title = { Text("Sign out everywhere?") },
        text = { Text("Every phone and browser signed in to your account will need to sign in again.") },
        confirmButton = {
            TextButton({
                confirmEverywhere = false
                scope.launch { try { model.signOutEverywhere() } catch (e: Exception) { error = ApiError.from(e).message } }
            }) { Text("Sign out on all devices", color = MaterialTheme.colorScheme.error) }
        },
        dismissButton = { TextButton({ confirmEverywhere = false }) { Text("Cancel") } },
    )

    revokeTarget?.let { d ->
        AlertDialog(
            onDismissRequest = { revokeTarget = null },
            title = { Text("Sign out ${d.name.ifBlank { "this device" }}?") },
            confirmButton = {
                TextButton({
                    revokeTarget = null
                    scope.launch {
                        try { model.api.revokeDevice(d.id); devices.load { model.api.devices() } }
                        catch (e: Exception) { error = ApiError.from(e).message }
                    }
                }) { Text("Sign out", color = MaterialTheme.colorScheme.error) }
            },
            dismissButton = { TextButton({ revokeTarget = null }) { Text("Cancel") } },
        )
    }
}

private fun platformIcon(platform: String) = when (platform) {
    "ios" -> Icons.Outlined.PhoneIphone
    "android" -> Icons.Outlined.PhoneAndroid
    "watchos" -> Icons.Outlined.Watch
    else -> Icons.Outlined.Computer
}
