package com.jobshout.app.ui.screens

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.ArrowBack
import androidx.compose.material.icons.automirrored.outlined.Send
import androidx.compose.material.icons.outlined.CheckCircle
import androidx.compose.material.icons.outlined.Payments
import androidx.compose.material.icons.outlined.Schedule
import androidx.compose.material.icons.outlined.Search
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TopAppBar
import androidx.compose.runtime.Composable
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
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.navigation.NavController
import com.jobshout.app.ui.EmptyState
import com.jobshout.app.ui.ErrorBanner
import com.jobshout.app.ui.LabeledValue
import com.jobshout.app.ui.Routes
import com.jobshout.app.ui.isTab
import com.jobshout.app.ui.SectionHeader
import com.jobshout.kit.domain.BidForm
import com.jobshout.kit.domain.FreelanceCatalog
import com.jobshout.kit.domain.FreelanceProject
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

/** Freelance gigs on jobshout.com (iOS `FreelanceProjectsView`), searchable by title, summary or skill. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun FreelanceScreen(nav: NavController) {
    var search by rememberSaveable { mutableStateOf("") }
    val shown = FreelanceCatalog.search(search)

    Column(Modifier.fillMaxSize()) {
        TopAppBar(
            title = { Text("Freelance") },
            navigationIcon = { if (!isTab(Routes.FREELANCE)) IconButton({ nav.popBackStack() }) { Icon(Icons.AutoMirrored.Outlined.ArrowBack, "Back") } },
        )
        LazyColumn(Modifier.fillMaxSize()) {
            item {
                Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    Text("Freelance gigs on jobshout.com", style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.Bold)
                    Text("Marketplace listings to bid on — not your org’s workspace board projects.",
                        color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
                OutlinedTextField(
                    search, { search = it },
                    placeholder = { Text("React, design, writing…") },
                    leadingIcon = { Icon(Icons.Outlined.Search, null) },
                    singleLine = true,
                    modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp).testTag("freelance-search"),
                )
                Spacer(Modifier.height(8.dp))
            }
            items(shown, key = { it.id }) { p ->
                ProjectRow(p, Modifier.testTag("freelance-project-row")) { nav.navigate(Routes.freelance(p.id)) }
                HorizontalDivider(color = MaterialTheme.colorScheme.surfaceVariant)
            }
            if (shown.isEmpty()) item { EmptyState("No results for “${search.trim()}”") }
            item {
                Text("Same catalog as jobshout.com /projects. Workspace agent tasks live under Work.",
                    Modifier.padding(16.dp), style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
        }
    }
}

@Composable
private fun ProjectRow(p: FreelanceProject, modifier: Modifier, onClick: () -> Unit) {
    Column(modifier.fillMaxWidth().clickable(onClick = onClick).padding(horizontal = 16.dp, vertical = 10.dp),
        verticalArrangement = Arrangement.spacedBy(6.dp)) {
        Row {
            Text(p.kind.label.replaceFirstChar { it.uppercase() }, Modifier.weight(1f),
                style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
            Text("${p.bidCount} bids", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
        Text(p.title, fontWeight = FontWeight.SemiBold, maxLines = 2, overflow = TextOverflow.Ellipsis)
        Text(p.summary, color = MaterialTheme.colorScheme.onSurfaceVariant, maxLines = 2, overflow = TextOverflow.Ellipsis)
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text(p.budget.display, fontWeight = FontWeight.SemiBold)
            Text("  ·  ${p.posted}", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
        Skills(p.skills.take(4))
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun Skills(skills: List<String>) {
    FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
        skills.forEach {
            Text(it, Modifier
                .background(MaterialTheme.colorScheme.surfaceVariant, RoundedCornerShape(50))
                .padding(horizontal = 10.dp, vertical = 4.dp),
                style = MaterialTheme.typography.labelMedium)
        }
    }
}

/** One gig (iOS `FreelanceProjectDetailView`). */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun FreelanceProjectScreen(nav: NavController, projectId: String) {
    val p = FreelanceCatalog.project(projectId)
    Column(Modifier.fillMaxSize()) {
        TopAppBar(
            title = { Text("Project") },
            navigationIcon = { IconButton({ nav.popBackStack() }) { Icon(Icons.AutoMirrored.Outlined.ArrowBack, "Back") } },
        )
        if (p == null) { EmptyState("Project not found"); return@Column }
        Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(bottom = 24.dp)) {
            Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Text(p.title, style = MaterialTheme.typography.titleLarge, fontWeight = FontWeight.Bold)
                Text(p.summary, color = MaterialTheme.colorScheme.onSurfaceVariant)
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Icon(Icons.Outlined.Payments, null, Modifier.size(18.dp)); Spacer(Modifier.width(4.dp)); Text(p.budget.display)
                    Spacer(Modifier.width(16.dp))
                    Icon(Icons.Outlined.Schedule, null, Modifier.size(18.dp)); Spacer(Modifier.width(4.dp)); Text(p.duration)
                }
                Text("${p.bidCount} bids · Posted ${p.posted}", style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
            SectionHeader("About")
            Text(p.description, Modifier.padding(horizontal = 16.dp))
            SectionHeader("Deliverables")
            p.deliverables.forEach {
                Row(Modifier.padding(horizontal = 16.dp, vertical = 4.dp), verticalAlignment = Alignment.CenterVertically) {
                    Icon(Icons.Outlined.CheckCircle, null, Modifier.size(18.dp), tint = MaterialTheme.colorScheme.primary)
                    Spacer(Modifier.width(8.dp)); Text(it)
                }
            }
            SectionHeader("Skills")
            Column(Modifier.padding(horizontal = 16.dp)) { Skills(p.skills) }
            SectionHeader("Client")
            LabeledValue("Name", p.client.name)
            LabeledValue("Location", p.client.location)
            LabeledValue("Projects posted", "${p.client.projectsPosted}")
            LabeledValue("Hire rate", p.client.hireRate)
            Button({ nav.navigate(Routes.freelanceBid(p.id)) },
                Modifier.fillMaxWidth().padding(16.dp).height(48.dp).testTag("submit-bid")) {
                Icon(Icons.AutoMirrored.Outlined.Send, null); Spacer(Modifier.width(6.dp)); Text("Submit a bid", fontWeight = FontWeight.SemiBold)
            }
        }
    }
}

/**
 * Bid form (iOS `SubmitBidView`), with the same checks. As on iOS the submit is
 * a stand-in until the jobshout.com bids API can be reached from the apps.
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun SubmitBidScreen(nav: NavController, projectId: String) {
    val p = FreelanceCatalog.project(projectId)
    var form by remember { mutableStateOf(BidForm()) }
    var errors by remember { mutableStateOf<Map<String, String>>(emptyMap()) }
    var pending by remember { mutableStateOf(false) }
    var submitted by rememberSaveable { mutableStateOf(false) }
    val scope = rememberCoroutineScope()

    Column(Modifier.fillMaxSize().imePadding()) {
        TopAppBar(
            title = { Text("Submit bid") },
            navigationIcon = { IconButton({ nav.popBackStack() }) { Icon(Icons.AutoMirrored.Outlined.ArrowBack, "Back") } },
        )
        when {
            p == null -> EmptyState("Project not found")
            submitted -> Column(Modifier.fillMaxSize().padding(24.dp), verticalArrangement = Arrangement.spacedBy(12.dp),
                horizontalAlignment = Alignment.CenterHorizontally) {
                Spacer(Modifier.height(48.dp))
                Icon(Icons.Outlined.CheckCircle, null, Modifier.size(56.dp), tint = MaterialTheme.colorScheme.primary)
                Text("Bid submitted", style = MaterialTheme.typography.titleLarge, fontWeight = FontWeight.Bold)
                Text("Your proposal for ${p.title} is with the client. They can shortlist or message you from their project inbox.",
                    color = MaterialTheme.colorScheme.onSurfaceVariant)
                OutlinedButton({ nav.popBackStack() }, Modifier.testTag("back-to-project")) { Text("Back to project") }
            }
            else -> Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(bottom = 24.dp)) {
                Text("Client budget: ${p.budget.display} · ${p.kind.label}", Modifier.padding(16.dp),
                    color = MaterialTheme.colorScheme.onSurfaceVariant)
                @Composable
                fun field(key: String, label: String, value: String, number: Boolean = false, lines: Int = 1, onChange: (String) -> Unit) {
                    OutlinedTextField(value, onChange, label = { Text(label) },
                        singleLine = lines == 1, minLines = lines, maxLines = if (lines == 1) 1 else 12,
                        isError = key in errors, supportingText = errors[key]?.let { e -> { Text(e) } },
                        keyboardOptions = if (number) KeyboardOptions(keyboardType = KeyboardType.Decimal) else KeyboardOptions.Default,
                        modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp).testTag("bid-$key"))
                }
                if (p.isHourly) {
                    SectionHeader("Your rate")
                    field("hourly_rate", "Hourly rate (USD)", form.hourlyRate, number = true) { form = form.copy(hourlyRate = it) }
                    field("estimated_hours", "Estimated hours", form.estimatedHours, number = true) { form = form.copy(estimatedHours = it) }
                } else {
                    SectionHeader("Your bid")
                    field("amount", "Fixed amount (USD)", form.amount, number = true) { form = form.copy(amount = it) }
                }
                SectionHeader("Proposal")
                field("proposal", "How you'll deliver this", form.proposal, lines = 5) { form = form.copy(proposal = it) }
                field("delivery_timeline", "Delivery timeline", form.delivery) { form = form.copy(delivery = it) }
                if (errors.isNotEmpty()) ErrorBanner("Fix the highlighted fields and try again.")
                Button(
                    {
                        errors = form.errors(p)
                        if (errors.isEmpty()) scope.launch { pending = true; delay(600); pending = false; submitted = true }
                    },
                    Modifier.fillMaxWidth().padding(16.dp).height(48.dp).testTag("submit-bid-button"),
                    enabled = !pending,
                ) {
                    if (pending) CircularProgressIndicator(Modifier.size(20.dp), strokeWidth = 2.dp)
                    else Text("Submit bid", fontWeight = FontWeight.SemiBold)
                }
            }
        }
    }
}
