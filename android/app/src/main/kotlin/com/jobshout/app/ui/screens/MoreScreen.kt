package com.jobshout.app.ui.screens

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.KeyboardArrowRight
import androidx.compose.material.icons.outlined.AccountCircle
import androidx.compose.material.icons.outlined.Phone
import androidx.compose.material.icons.outlined.Schedule
import androidx.compose.material.icons.outlined.WorkOutline
import androidx.compose.material.icons.outlined.VerifiedUser
import androidx.compose.material3.Badge
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.ListItem
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TopAppBar
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.testTag
import androidx.navigation.NavController
import com.jobshout.app.AppModel
import com.jobshout.app.ui.Routes

/**
 * Everything past the four main tabs, as on iPhone (where Approvals and Me sit
 * under More).
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun MoreScreen(model: AppModel, nav: NavController) {
    val pending by model.pendingApprovals.collectAsState()
    val hasPhone by model.hasPhone.collectAsState()
    LaunchedEffect(Unit) { model.refreshApprovalCount() }

    Column(Modifier.fillMaxSize()) {
        TopAppBar(title = { Text("More") })
        MoreRow("Approvals", Icons.Outlined.VerifiedUser, "more-approvals",
            if (pending > 0) "$pending waiting for you" else "Nothing waiting", pending) { nav.navigate(Routes.APPROVALS) }
        if (hasPhone) MoreRow("Phone", Icons.Outlined.Phone, "more-phone", "Call people in your workspace") { nav.navigate(Routes.PHONE) }
        MoreRow("Schedules", Icons.Outlined.Schedule, "more-schedules", "Agent runs on a timetable") { nav.navigate(Routes.SCHEDULES) }
        MoreRow("Freelance", Icons.Outlined.WorkOutline, "more-freelance", "Gigs on jobshout.com") { nav.navigate(Routes.FREELANCE) }
        MoreRow("Me", Icons.Outlined.AccountCircle, "more-me", "Account, signed-in devices, sign out") { nav.navigate(Routes.ME) }
    }
}

@Composable
private fun MoreRow(title: String, icon: ImageVector, tag: String, subtitle: String, badge: Int = 0, onClick: () -> Unit) {
    ListItem(
        modifier = Modifier.clickable(onClick = onClick).testTag(tag),
        leadingContent = { Icon(icon, null) },
        headlineContent = { Text(title) },
        supportingContent = { Text(subtitle) },
        trailingContent = {
            if (badge > 0) Badge { Text("$badge") }
            else Icon(Icons.AutoMirrored.Outlined.KeyboardArrowRight, null)
        },
    )
    HorizontalDivider(color = MaterialTheme.colorScheme.surfaceVariant)
}
