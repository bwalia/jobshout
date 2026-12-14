package com.jobshout.app.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.ErrorOutline
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.Stable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.jobshout.app.AppModel
import com.jobshout.app.ui.theme.Brand
import com.jobshout.kit.api.ApiError
import com.jobshout.kit.api.Dates
import com.jobshout.kit.domain.StatusStyle
import com.jobshout.kit.domain.StatusTone
import com.jobshout.kit.live.LiveEventsClient
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import java.time.Instant

/**
 * A value loaded from the API, with when it was last loaded so screens can
 * say how fresh it is instead of implying it's live.
 */
@Stable
class Resource<T> {
    var value by mutableStateOf<T?>(null); private set
    var error by mutableStateOf<ApiError?>(null); private set
    var loadedAt by mutableStateOf<Instant?>(null); private set
    var isLoading by mutableStateOf(false); private set

    suspend fun load(fetch: suspend () -> T) {
        isLoading = true
        try {
            value = fetch()
            loadedAt = Instant.now()
            error = null
        } catch (e: CancellationException) {
            throw e // a newer load replaced this one
        } catch (e: Throwable) {
            error = ApiError.from(e)
        } finally {
            isLoading = false
        }
    }
}

/** Loading, the value, or a retryable error; a stale value keeps showing with a banner. */
@Composable
fun <T> ResourceView(resource: Resource<T>, retry: suspend () -> Unit, content: @Composable (T) -> Unit) {
    val scope = rememberCoroutineScope()
    val value = resource.value
    val error = resource.error
    when {
        value != null -> Column(Modifier.fillMaxSize()) {
            if (error != null) ErrorBanner(error.message)
            Box(Modifier.weight(1f)) { content(value) }
        }
        error != null -> Column(
            Modifier.fillMaxSize().padding(32.dp),
            verticalArrangement = Arrangement.Center,
            horizontalAlignment = Alignment.CenterHorizontally,
        ) {
            Icon(Icons.Outlined.ErrorOutline, null, Modifier.size(40.dp), tint = MaterialTheme.colorScheme.error)
            Spacer(Modifier.size(12.dp))
            Text("Couldn't load", style = MaterialTheme.typography.titleMedium)
            Text(error.message, textAlign = TextAlign.Center, color = MaterialTheme.colorScheme.onSurfaceVariant)
            Spacer(Modifier.size(16.dp))
            Button(onClick = { scope.launch { retry() } }) { Text("Try again") }
        }
        else -> Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) { CircularProgressIndicator() }
    }
}

@Composable
fun ErrorBanner(message: String, modifier: Modifier = Modifier) {
    Row(
        modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 8.dp)
            .clip(RoundedCornerShape(10.dp)).background(MaterialTheme.colorScheme.error)
            .padding(horizontal = 12.dp, vertical = 8.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Icon(Icons.Outlined.ErrorOutline, null, tint = Color.White, modifier = Modifier.size(18.dp))
        Spacer(Modifier.width(8.dp))
        Text(message, color = Color.White, style = MaterialTheme.typography.bodySmall)
    }
}

@Composable
fun EmptyState(title: String, body: String? = null, modifier: Modifier = Modifier) {
    Column(modifier.fillMaxWidth().padding(32.dp), horizontalAlignment = Alignment.CenterHorizontally) {
        Text(title, style = MaterialTheme.typography.titleMedium, textAlign = TextAlign.Center)
        if (body != null) Text(body, color = MaterialTheme.colorScheme.onSurfaceVariant, textAlign = TextAlign.Center)
    }
}

fun StatusTone.color(): Color = when (this) {
    StatusTone.RUNNING -> Color(0xFF2F6FDE)
    StatusTone.WAITING -> Brand.Amber
    StatusTone.REVIEW -> Color(0xFF8A4FD1)
    StatusTone.SUCCESS -> Color(0xFF5E7A2E)
    StatusTone.FAILURE -> Color(0xFFC62828)
    StatusTone.NEUTRAL -> Color(0xFF7A6F69)
}

/** One vocabulary for every status string; unknown values render neutrally. */
@Composable
fun StatusPill(status: String) {
    val style = StatusStyle.of(status)
    val c = style.tone.color()
    Text(
        style.label,
        color = c,
        fontSize = 12.sp,
        fontWeight = FontWeight.SemiBold,
        modifier = Modifier.clip(CircleShape).background(c.copy(alpha = 0.14f))
            .padding(horizontal = 8.dp, vertical = 3.dp)
            .semantics { contentDescription = "Status: ${style.label}" },
    )
}

@Composable
fun AgentAvatar(name: String, size: Dp = 40.dp) {
    Box(
        Modifier.size(size).clip(RoundedCornerShape(size * 0.28f))
            .background(Brush.linearGradient(listOf(Brand.Rose, Brand.Raspberry))),
        contentAlignment = Alignment.Center,
    ) {
        Text(name.take(1).uppercase(), color = Color.White, fontWeight = FontWeight.SemiBold, fontSize = (size.value * 0.45f).sp)
    }
}

/** "Updated 2 min ago · Live". Never claims live when the socket is down. */
@Composable
fun SyncFooter(model: AppModel, loadedAt: Instant?) {
    val live by model.liveState.collectAsState()
    val liveText = when (live) {
        LiveEventsClient.State.CONNECTED -> "Live"
        LiveEventsClient.State.CONNECTING -> "Connecting…"
        LiveEventsClient.State.DISCONNECTED -> "Not live"
    }
    Row(Modifier.padding(horizontal = 16.dp, vertical = 8.dp), verticalAlignment = Alignment.CenterVertically) {
        Box(Modifier.size(7.dp).clip(CircleShape).background(
            if (live == LiveEventsClient.State.CONNECTED) Brand.Sage else MaterialTheme.colorScheme.outline))
        Spacer(Modifier.width(6.dp))
        Text(
            if (loadedAt == null) liveText else "Updated ${Dates.relative(loadedAt)} · $liveText",
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
    }
}

@Composable
fun SectionHeader(title: String) {
    Text(
        title,
        style = MaterialTheme.typography.titleSmall,
        color = MaterialTheme.colorScheme.onSurfaceVariant,
        modifier = Modifier.padding(start = 16.dp, end = 16.dp, top = 20.dp, bottom = 6.dp),
    )
}

@Composable
fun LabeledValue(label: String, value: String) {
    Row(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 10.dp)) {
        Text(label, Modifier.weight(1f))
        Text(value, color = MaterialTheme.colorScheme.onSurfaceVariant)
    }
}
