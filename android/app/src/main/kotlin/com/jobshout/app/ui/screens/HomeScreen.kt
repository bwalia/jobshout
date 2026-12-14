package com.jobshout.app.ui.screens

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.navigation.NavController
import com.jobshout.app.AppModel
import com.jobshout.app.ui.EmptyState
import com.jobshout.app.ui.Resource
import com.jobshout.app.ui.ResourceView
import com.jobshout.app.ui.SectionHeader
import com.jobshout.app.ui.SyncFooter
import com.jobshout.app.ui.color
import com.jobshout.app.ui.revision
import com.jobshout.kit.api.HomeSummary
import com.jobshout.kit.domain.StatusTone
import com.jobshout.kit.live.LiveEvent
import kotlinx.coroutines.launch
import java.time.LocalTime

/** The command centre: what's running, what needs you, what just finished. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun HomeScreen(model: AppModel, nav: NavController) {
    val summary = remember { Resource<HomeSummary>() }
    var firstName by remember { mutableStateOf<String?>(null) }
    val pending by model.pendingApprovals.collectAsState()
    val scope = rememberCoroutineScope()
    suspend fun load() {
        summary.load { model.api.homeSummary() }
        model.refreshApprovalCount()
    }
    LaunchedEffect(revision(model, LiveEvent.Topic.WORK)) { load() }
    LaunchedEffect(Unit) { firstName = runCatching { model.api.me().fullName.split(" ").firstOrNull() }.getOrNull() }

    ResourceView(summary, ::load) { s ->
        PullToRefreshBox(summary.isLoading, { scope.launch { load() } }) {
            LazyColumn(Modifier.fillMaxWidth()) {
                item {
                    Text(greeting(firstName), style = MaterialTheme.typography.headlineSmall, fontWeight = FontWeight.Bold,
                        modifier = Modifier.padding(start = 16.dp, top = 24.dp, end = 16.dp, bottom = 12.dp))
                    Column(Modifier.padding(horizontal = 16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                        Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                            StatTile(s.running.size, "Running", StatusTone.RUNNING.color(), Modifier.weight(1f))
                            StatTile(pending, "Need approval", StatusTone.WAITING.color(), Modifier.weight(1f))
                        }
                        Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                            StatTile(s.review.size, "In review", StatusTone.REVIEW.color(), Modifier.weight(1f))
                            StatTile(s.totalAgents, "Agents", StatusTone.SUCCESS.color(), Modifier.weight(1f))
                        }
                    }
                    SyncFooter(model, summary.loadedAt)
                }
                if (s.running.isNotEmpty()) {
                    item { SectionHeader("Running now") }
                    items(s.running.take(5), key = { "r" + it.id }) { TaskRow(it) { nav.navigate(com.jobshout.app.ui.Routes.task(it.id)) } }
                }
                item { SectionHeader("Recent work") }
                if (s.recent.isEmpty()) item { EmptyState("Nothing yet", "Run an agent from the Agents tab.") }
                items(s.recent.take(8), key = { it.id }) { TaskRow(it) { nav.navigate(com.jobshout.app.ui.Routes.task(it.id)) } }
            }
        }
    }
}

private fun greeting(first: String?): String {
    val h = LocalTime.now().hour
    val part = if (h < 12) "Good morning" else if (h < 18) "Good afternoon" else "Good evening"
    return if (first.isNullOrBlank()) part else "$part, $first"
}

@Composable
private fun StatTile(value: Int, label: String, tint: Color, modifier: Modifier = Modifier) {
    Column(
        modifier.clip(RoundedCornerShape(16.dp)).background(MaterialTheme.colorScheme.surfaceContainer).padding(14.dp),
    ) {
        Text("$value", style = MaterialTheme.typography.headlineMedium, fontWeight = FontWeight.Bold, color = tint)
        Text(label, color = MaterialTheme.colorScheme.onSurfaceVariant)
    }
}
