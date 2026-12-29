package com.jobshout.app.ui.screens

import android.Manifest
import android.app.NotificationManager
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.provider.Settings
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.CallMade
import androidx.compose.material.icons.automirrored.filled.CallReceived
import androidx.compose.material.icons.automirrored.filled.VolumeUp
import androidx.compose.material.icons.automirrored.outlined.ArrowBack
import androidx.compose.material.icons.filled.Call
import androidx.compose.material.icons.filled.CallEnd
import androidx.compose.material.icons.filled.Mic
import androidx.compose.material.icons.filled.MicOff
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilledIconButton
import androidx.compose.material3.FilledTonalIconButton
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.IconButtonDefaults
import androidx.compose.material3.ListItem
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.LifecycleResumeEffect
import com.jobshout.app.AppModel
import com.jobshout.app.JobShoutApplication
import com.jobshout.app.ui.AgentAvatar
import com.jobshout.app.ui.ErrorBanner
import com.jobshout.app.ui.SectionHeader
import com.jobshout.kit.api.ApiError
import com.jobshout.kit.api.Dates
import com.jobshout.kit.api.PhoneCall
import com.jobshout.kit.api.PhonePerson
import com.jobshout.kit.calls.CallCenter
import com.jobshout.kit.calls.CallCenter.Phase
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import java.time.Duration
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter

private val Green = Color(0xFF1E8E3E)

/** Who can be called, and the calls so far. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun PhoneScreen(model: AppModel, onBack: (() -> Unit)?) {
    val context = LocalContext.current
    val app = context.applicationContext as JobShoutApplication
    val calls = app.calls
    val call by calls.call.collectAsState()
    val note by calls.note.collectAsState()
    val ended by calls.ended.collectAsState()
    var people by remember { mutableStateOf<List<PhonePerson>?>(null) }
    var history by remember { mutableStateOf<List<PhoneCall>>(emptyList()) }
    var error by remember { mutableStateOf<String?>(null) }
    var microphone by remember { mutableStateOf(app.media.microphone()) }
    var fullScreen by remember { mutableStateOf(true) }
    var wanted by remember { mutableStateOf<PhonePerson?>(null) }
    val ask = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { granted ->
        microphone = granted
        // Without it, dial() says what to do.
        wanted?.let { calls.dial(it.id, it.name) }
        wanted = null
    }
    LifecycleResumeEffect(Unit) {
        microphone = app.media.microphone()
        fullScreen = Build.VERSION.SDK_INT < Build.VERSION_CODES.UPSIDE_DOWN_CAKE ||
            context.getSystemService(NotificationManager::class.java).canUseFullScreenIntent()
        onPauseOrDispose {}
    }
    LaunchedEffect(ended) {
        // Who is online changes without a word, so ask while this is open.
        while (true) {
            try {
                coroutineScope {
                    val p = async { model.api.phonePeople() }
                    val h = async { model.api.phoneCalls() }
                    people = p.await()
                    history = h.await()
                }
                error = null
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                error = ApiError.from(e).message
            }
            delay(15_000)
        }
    }

    Column(Modifier.fillMaxSize()) {
        TopAppBar(
            title = { Text("Phone") },
            navigationIcon = { onBack?.let { IconButton(it) { Icon(Icons.AutoMirrored.Outlined.ArrowBack, "Back") } } },
        )
        LazyColumn(Modifier.fillMaxSize()) {
            if (!microphone) item {
                Hint("Allow the microphone now, so that you can answer while your phone is locked.", "Allow") {
                    ask.launch(Manifest.permission.RECORD_AUDIO)
                }
            }
            if (!fullScreen) item {
                Hint("Let calls show over the lock screen.", "Settings") {
                    if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
                        context.startActivity(Intent(Settings.ACTION_MANAGE_APP_USE_FULL_SCREEN_INTENT, Uri.parse("package:${context.packageName}")))
                    }
                }
            }
            if (note.isNotEmpty()) item { Text(note, Modifier.padding(16.dp).testTag("phone-note"), color = MaterialTheme.colorScheme.onSurfaceVariant) }
            error?.let { item { ErrorBanner(it, Modifier.padding(16.dp)) } }
            val others = people?.filter { !it.me }
            if (others != null) {
                item { SectionHeader("People") }
                if (others.isEmpty()) item { Text("Nobody else in your workspace has the phone yet.", Modifier.padding(16.dp)) }
            }
            items(others.orEmpty(), key = { "person-${it.id}" }) { p ->
                ListItem(
                    leadingContent = { AgentAvatar(p.name) },
                    headlineContent = { Text(p.name) },
                    supportingContent = { Text(if (p.online) "Online" else if (p.reachable) "Can be rung" else "Offline") },
                    trailingContent = {
                        FilledTonalIconButton(
                            onClick = {
                                if (microphone) calls.dial(p.id, p.name) else {
                                    wanted = p
                                    ask.launch(Manifest.permission.RECORD_AUDIO)
                                }
                            },
                            enabled = call == null,
                        ) { Icon(Icons.Filled.Call, "Call ${p.name}") }
                    },
                )
            }
            if (history.isNotEmpty()) item { SectionHeader("Your calls") }
            items(history, key = { "call-${it.id}" }) { HistoryRow(it) }
        }
    }
}

@Composable
private fun Hint(text: String, button: String, onClick: () -> Unit) = ListItem(
    headlineContent = { Text(text, style = MaterialTheme.typography.bodyMedium) },
    trailingContent = { TextButton(onClick) { Text(button) } },
)

private val TIME = DateTimeFormatter.ofPattern("d MMM HH:mm")

@Composable
private fun HistoryRow(c: PhoneCall) {
    val missed = !c.outgoing && c.status == "missed"
    val color = if (missed) MaterialTheme.colorScheme.error else MaterialTheme.colorScheme.onSurface
    val started = Dates.parse(c.startedAt)
    ListItem(
        leadingContent = {
            Icon(if (c.outgoing) Icons.AutoMirrored.Filled.CallMade else Icons.AutoMirrored.Filled.CallReceived, if (c.outgoing) "Outgoing" else "Incoming", tint = color)
        },
        headlineContent = { Text(c.with.name.ifBlank { "Customer" }, color = color) },
        supportingContent = {
            val how = howItWent(c)
            Text(if (c.fromAi) "$how · from the AI Receptionist" else if (c.ai) "$how · the AI Receptionist answered" else how)
        },
        trailingContent = { started?.let { Text(TIME.format(it.atZone(ZoneId.systemDefault()))) } },
    )
}

private fun howItWent(c: PhoneCall): String = when (c.status) {
    "missed" -> if (c.outgoing) "No answer" else "Missed"
    "rejected" -> if (c.outgoing) "Declined" else "You declined"
    "ringing", "connected" -> "In progress"
    else -> {
        val from = Dates.parse(c.answeredAt)
        val to = Dates.parse(c.endedAt)
        if (from != null && to != null) clock(Duration.between(from, to)) else "Ended"
    }
}

private fun clock(d: Duration): String = d.seconds.coerceAtLeast(0).let { "%d:%02d".format(it / 60, it % 60) }

/** The call itself, full screen. [answer] asks for the microphone first if need be. */
@Composable
fun InCall(call: CallCenter.Call, calls: CallCenter, answer: () -> Unit) {
    var now by remember { mutableStateOf(Instant.now()) }
    LaunchedEffect(call.since) {
        while (call.since != null) {
            now = Instant.now()
            delay(500)
        }
    }
    Surface(Modifier.fillMaxSize()) {
        Column(
            Modifier.fillMaxSize().statusBarsPadding().navigationBarsPadding().padding(24.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
        ) {
            Spacer(Modifier.weight(1f))
            AgentAvatar(call.name, 112.dp)
            Spacer(Modifier.height(16.dp))
            Text(call.name.ifBlank { "JobShout call" }, style = MaterialTheme.typography.headlineLarge, textAlign = TextAlign.Center)
            Text(
                when (call.phase) {
                    Phase.INCOMING -> "JobShout call"
                    Phase.CALLING -> "Calling…"
                    Phase.RINGING -> "Ringing…"
                    Phase.CONNECTING -> "Connecting…"
                    Phase.RECONNECTING -> "Reconnecting…"
                    Phase.CONNECTED -> clock(Duration.between(call.since ?: now, now))
                },
                Modifier.testTag("call-status"),
                style = MaterialTheme.typography.titleMedium,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            if (call.fromAi) Text("From the AI Receptionist", style = MaterialTheme.typography.bodySmall)
            Spacer(Modifier.weight(2f))
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceEvenly) {
                if (call.phase == Phase.INCOMING) {
                    Round(Icons.Filled.CallEnd, "Reject", MaterialTheme.colorScheme.error, Color.White, calls::end)
                    Round(Icons.Filled.Call, "Accept", Green, Color.White, answer)
                } else {
                    val off = MaterialTheme.colorScheme.surfaceVariant to MaterialTheme.colorScheme.onSurfaceVariant
                    val on = MaterialTheme.colorScheme.onSurface to MaterialTheme.colorScheme.surface
                    val (mb, mf) = if (call.muted) on else off
                    Round(if (call.muted) Icons.Filled.MicOff else Icons.Filled.Mic, if (call.muted) "Unmute" else "Mute", mb, mf) { calls.setMuted(!call.muted) }
                    val (sb, sf) = if (call.speaker) on else off
                    Round(Icons.AutoMirrored.Filled.VolumeUp, if (call.speaker) "Speaker off" else "Speaker", sb, sf) { calls.setSpeaker(!call.speaker) }
                    Round(Icons.Filled.CallEnd, "End call", MaterialTheme.colorScheme.error, Color.White, calls::end)
                }
            }
            Spacer(Modifier.height(24.dp))
        }
    }
}

@Composable
private fun Round(icon: ImageVector, label: String, back: Color, front: Color, onClick: () -> Unit) {
    FilledIconButton(onClick, Modifier.size(72.dp), colors = IconButtonDefaults.filledIconButtonColors(back, front)) {
        Icon(icon, label, Modifier.size(32.dp))
    }
}
