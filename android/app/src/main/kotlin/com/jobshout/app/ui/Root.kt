package com.jobshout.app.ui

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.AccountCircle
import androidx.compose.material.icons.outlined.AutoAwesome
import androidx.compose.material.icons.outlined.Home
import androidx.compose.material.icons.outlined.Layers
import androidx.compose.material.icons.outlined.VerifiedUser
import androidx.compose.material3.Badge
import androidx.compose.material3.BadgedBox
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.NavigationBar
import androidx.compose.material3.NavigationBarItem
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.navigation.NavGraph.Companion.findStartDestination
import androidx.navigation.NavHostController
import androidx.navigation.compose.NavHost
import androidx.navigation.compose.composable
import androidx.navigation.compose.currentBackStackEntryAsState
import androidx.navigation.compose.rememberNavController
import com.jobshout.app.AppModel
import com.jobshout.app.MainActivity
import com.jobshout.app.ui.screens.AgentDetailScreen
import com.jobshout.app.ui.screens.AgentsScreen
import com.jobshout.app.ui.screens.ApprovalDetailScreen
import com.jobshout.app.ui.screens.ApprovalsScreen
import com.jobshout.app.ui.screens.CallAgentScreen
import com.jobshout.app.ui.screens.HomeScreen
import com.jobshout.app.ui.screens.MeScreen
import com.jobshout.app.ui.screens.SignInScreen
import com.jobshout.app.ui.screens.TaskDetailScreen
import com.jobshout.app.ui.screens.WorkScreen
import com.jobshout.kit.live.LiveEvent

@Composable
fun JobShoutRoot(model: AppModel, activity: MainActivity) {
    val phase by model.phase.collectAsState()
    when (phase) {
        AppModel.Phase.LAUNCHING -> Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) { CircularProgressIndicator() }
        AppModel.Phase.SIGNED_OUT -> SignInScreen(model, activity)
        AppModel.Phase.SIGNED_IN -> MainScaffold(model, activity)
    }
}

/** Typed-ish routes, so one graph holds agents, tasks and approvals. */
object Routes {
    const val HOME = "home"
    const val AGENTS = "agents"
    const val WORK = "work"
    const val APPROVALS = "approvals"
    const val ME = "me"
    fun agent(id: String) = "agent/$id"
    fun runAgent(id: String) = "agent/$id/run"
    fun task(id: String) = "task/$id"
    fun approval(id: String) = "approval/$id"
}

private data class Tab(val route: String, val label: String, val icon: ImageVector)

private val tabs = listOf(
    Tab(Routes.HOME, "Home", Icons.Outlined.Home),
    Tab(Routes.AGENTS, "Agents", Icons.Outlined.AutoAwesome),
    Tab(Routes.WORK, "Work", Icons.Outlined.Layers),
    Tab(Routes.APPROVALS, "Approvals", Icons.Outlined.VerifiedUser),
    Tab(Routes.ME, "Me", Icons.Outlined.AccountCircle),
)

@Composable
private fun MainScaffold(model: AppModel, activity: MainActivity) {
    val nav = rememberNavController()
    val pending by model.pendingApprovals.collectAsState()
    val focus by model.approvalsFocus.collectAsState()
    val entry by nav.currentBackStackEntryAsState()
    val current = entry?.destination?.route

    LaunchedEffect(focus) { if (focus > 0) nav.selectTab(Routes.APPROVALS) }

    Scaffold(
        bottomBar = {
            NavigationBar {
                tabs.forEach { tab ->
                    NavigationBarItem(
                        selected = current == tab.route,
                        onClick = { nav.selectTab(tab.route) },
                        label = { Text(tab.label) },
                        icon = {
                            if (tab.route == Routes.APPROVALS && pending > 0) {
                                BadgedBox(badge = { Badge { Text("$pending") } }) { Icon(tab.icon, null) }
                            } else Icon(tab.icon, null)
                        },
                    )
                }
            }
        },
    ) { padding ->
        NavHost(nav, startDestination = Routes.HOME, modifier = Modifier.padding(padding)) {
            composable(Routes.HOME) { HomeScreen(model, nav) }
            composable(Routes.AGENTS) { AgentsScreen(model, nav) }
            composable(Routes.WORK) { WorkScreen(model, nav) }
            composable(Routes.APPROVALS) { ApprovalsScreen(model, nav) }
            composable(Routes.ME) { MeScreen(model) }
            composable("agent/{id}") { AgentDetailScreen(model, nav, it.arguments?.getString("id")!!, activity) }
            composable("agent/{id}/run") { CallAgentScreen(model, nav, it.arguments?.getString("id")!!) }
            composable("task/{id}") { TaskDetailScreen(model, nav, it.arguments?.getString("id")!!) }
            composable("approval/{id}") { ApprovalDetailScreen(model, nav, it.arguments?.getString("id")!!, activity) }
        }
    }
}

private fun NavHostController.selectTab(route: String) = navigate(route) {
    popUpTo(graph.findStartDestination().id) { saveState = true }
    launchSingleTop = true
    restoreState = true
}

/** The revision for [topic]; key a LaunchedEffect on it to refetch on live events. */
@Composable
fun revision(model: AppModel, topic: LiveEvent.Topic): Int {
    val r by model.revisions.collectAsState()
    return r[topic] ?: 0
}
