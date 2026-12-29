package com.jobshout.app.ui

import com.jobshout.app.push.AskForNotifications
import android.net.Uri
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.Chat
import androidx.compose.material.icons.outlined.AutoAwesome
import androidx.compose.material.icons.outlined.Home
import androidx.compose.material.icons.outlined.Phone
import androidx.compose.material.icons.outlined.Layers
import androidx.compose.material.icons.outlined.MoreHoriz
import androidx.compose.material3.Badge
import androidx.compose.material3.BadgedBox
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.widthIn
import androidx.compose.material3.NavigationRail
import androidx.compose.material3.NavigationRailItem
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.unit.dp
import androidx.compose.material.icons.outlined.Schedule
import androidx.compose.material.icons.outlined.WorkOutline
import androidx.compose.material.icons.outlined.VerifiedUser
import androidx.compose.material.icons.outlined.AccountCircle
import androidx.compose.material3.NavigationBar
import androidx.compose.material3.NavigationBarItem
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.navigation.NavGraph.Companion.findStartDestination
import androidx.navigation.NavHostController
import androidx.navigation.NavType
import androidx.navigation.navArgument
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
import com.jobshout.app.ui.screens.ChatListScreen
import com.jobshout.app.ui.screens.ChatSessionScreen
import com.jobshout.app.ui.screens.HomeScreen
import com.jobshout.app.ui.screens.MeScreen
import com.jobshout.app.ui.screens.MoreScreen
import com.jobshout.app.ui.screens.PhoneScreen
import com.jobshout.app.ui.screens.FreelanceProjectScreen
import com.jobshout.app.ui.screens.FreelanceScreen
import com.jobshout.app.ui.screens.SubmitBidScreen
import com.jobshout.app.ui.screens.NewScheduleScreen
import com.jobshout.app.ui.screens.SchedulesScreen
import com.jobshout.app.ui.screens.TaskBoardScreen
import com.jobshout.app.ui.screens.NewTaskScreen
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
    const val PHONE = "phone"
    const val CHAT = "chat"
    const val MORE = "more"
    const val BOARD = "board"
    const val SCHEDULES = "schedules"
    const val NEW_SCHEDULE = "schedules/new"
    const val FREELANCE = "freelance"
    fun freelance(id: String) = "freelance/$id"
    fun freelanceBid(id: String) = "freelance/$id/bid"
    fun agent(id: String) = "agent/$id"
    fun runAgent(id: String) = "agent/$id/run"
    fun newTask(agentId: String) = "agent/$agentId/new-task"
    fun task(id: String) = "task/$id"
    fun approval(id: String) = "approval/$id"
    fun chat(id: String, title: String?) = "chat/$id" + (title?.let { "?title=" + Uri.encode(it) } ?: "")
}

private data class Tab(val route: String, val label: String, val icon: ImageVector)

private val home = Tab(Routes.HOME, "Home", Icons.Outlined.Home)
private val agents = Tab(Routes.AGENTS, "Agents", Icons.Outlined.AutoAwesome)
private val chat = Tab(Routes.CHAT, "Chat", Icons.AutoMirrored.Outlined.Chat)
private val work = Tab(Routes.WORK, "Work", Icons.Outlined.Layers)

// Phone: iPhone order, Home, Agents, Chat, then the rest. Approvals, Me,
// Schedules and Freelance sit under More, which carries the approvals badge.
private val barTabs = listOf(home, agents, chat, work, Tab(Routes.MORE, "More", Icons.Outlined.MoreHoriz))

// Tablet: a rail has room for every section, as the iPad tab bar shows them all.
private val railTabs = listOf(
    home, agents, chat, work,
    Tab(Routes.SCHEDULES, "Schedules", Icons.Outlined.Schedule),
    Tab(Routes.FREELANCE, "Freelance", Icons.Outlined.WorkOutline),
    Tab(Routes.APPROVALS, "Approvals", Icons.Outlined.VerifiedUser),
    Tab(Routes.ME, "Me", Icons.Outlined.AccountCircle),
)

private val phoneTab = Tab(Routes.PHONE, "Phone", Icons.Outlined.Phone)

/** Sections under More on a phone; each is a tab of its own on the rail. */
private val moreRoutes = setOf(Routes.PHONE, Routes.SCHEDULES, Routes.FREELANCE, Routes.APPROVALS, Routes.ME)

/**
 * The routes that are tabs in the current layout. A screen that is a tab has no
 * back arrow (on a tablet, Approvals, Me, Schedules and Freelance are tabs).
 */
val LocalTabRoutes = staticCompositionLocalOf { barTabs.map { it.route }.toSet() }

/** Whether [route] is a tab here, so its screen shows no back arrow. */
@Composable
fun isTab(route: String) = route in LocalTabRoutes.current

/** Content wider than this reads badly; on a tablet it is centred. */
private val MaxContentWidth = 840.dp

@Composable
private fun MainScaffold(model: AppModel, activity: MainActivity) {
    val nav = rememberNavController()
    val pending by model.pendingApprovals.collectAsState()
    val focus by model.approvalsFocus.collectAsState()
    val taskFocus by model.taskFocus.collectAsState()
    val hasPhone by model.hasPhone.collectAsState()
    val phoneFocus by model.phoneFocus.collectAsState()
    val entry by nav.currentBackStackEntryAsState()
    val current = entry?.destination?.route

    AskForNotifications()

    BoxWithConstraints(Modifier.fillMaxSize()) {
        // A rail needs ~520dp for eight items, so a phone on its side keeps the bar.
        val rail = maxWidth >= 600.dp && maxHeight >= 520.dp
        val tabs = if (!rail) barTabs else if (hasPhone) railTabs.take(4) + phoneTab + railTabs.drop(4) else railTabs

        // The lit tab is the stack you're in, so "Ask in chat" from an agent stays
        // under Agents. It changes on a tab tap, or when a tab's root is showing
        // (which covers Back to Home).
        var activeTab by rememberSaveable { mutableStateOf(Routes.HOME) }
        LaunchedEffect(current, rail) { tabs.firstOrNull { it.route == current }?.let { activeTab = it.route } }
        // After a rotation or a window resize the active section may not be a tab here.
        val lit = when {
            tabs.any { it.route == activeTab } -> activeTab
            !rail && activeTab in moreRoutes -> Routes.MORE
            else -> null
        }

        fun select(route: String) {
            activeTab = route
            nav.selectTab(route)
        }

        // A notification tap opens Approvals: a tab on the rail, under More on a phone.
        // The handled count is saved so a rotation doesn't open it again.
        var seenFocus by rememberSaveable { mutableIntStateOf(0) }
        LaunchedEffect(focus) {
            if (focus > seenFocus) {
                seenFocus = focus
                if (rail) select(Routes.APPROVALS) else {
                    select(Routes.MORE)
                    if (current != Routes.APPROVALS) nav.navigate(Routes.APPROVALS) { launchSingleTop = true }
                }
            }
        }
        // A missed-call notification opens the phone. Started by the tap, the app
        // has yet to learn that there is one.
        var seenPhone by rememberSaveable { mutableIntStateOf(0) }
        LaunchedEffect(phoneFocus, hasPhone) {
            if (phoneFocus > seenPhone && hasPhone) {
                seenPhone = phoneFocus
                if (rail) select(Routes.PHONE) else {
                    select(Routes.MORE)
                    if (current != Routes.PHONE) nav.navigate(Routes.PHONE) { launchSingleTop = true }
                }
            }
        }
        // A finished-task notification opens that task, under Work.
        var seenTask by rememberSaveable { mutableIntStateOf(0) }
        LaunchedEffect(taskFocus) {
            val (n, id) = taskFocus ?: return@LaunchedEffect
            if (n > seenTask) {
                seenTask = n
                select(Routes.WORK)
                nav.navigate(Routes.task(id))
            }
        }

        val badgedRoute = if (rail) Routes.APPROVALS else Routes.MORE
        val icon: @Composable (Tab) -> Unit = { tab ->
            if (tab.route == badgedRoute && pending > 0) {
                BadgedBox(badge = { Badge { Text("$pending") } }) { Icon(tab.icon, null) }
            } else Icon(tab.icon, null)
        }

        Row(Modifier.fillMaxSize()) {
            if (rail) {
                NavigationRail(Modifier.testTag("nav-rail")) {
                    Spacer(Modifier.weight(1f))
                    tabs.forEach { tab ->
                        NavigationRailItem(lit == tab.route, { select(tab.route) }, { icon(tab) }, label = { Text(tab.label) })
                    }
                    Spacer(Modifier.weight(1f))
                }
            }
            Scaffold(
                modifier = Modifier.weight(1f),
                bottomBar = {
                    if (!rail) NavigationBar {
                        tabs.forEach { tab ->
                            NavigationBarItem(lit == tab.route, { select(tab.route) }, { icon(tab) }, label = { Text(tab.label) })
                        }
                    }
                },
            ) { padding ->
                CompositionLocalProvider(LocalTabRoutes provides tabs.map { it.route }.toSet()) {
                    // Centred at a readable width on a tablet; edge to edge on a phone.
                    Box(Modifier.fillMaxSize().padding(padding), contentAlignment = Alignment.TopCenter) {
                        AppNavHost(model, nav, activity, Modifier.widthIn(max = MaxContentWidth).fillMaxSize())
                    }
                }
            }
        }
    }
}

@Composable
private fun AppNavHost(model: AppModel, nav: NavHostController, activity: MainActivity, modifier: Modifier) {
    NavHost(nav, startDestination = Routes.HOME, modifier = modifier) {
        composable(Routes.HOME) { HomeScreen(model, nav) }
        composable(Routes.AGENTS) { AgentsScreen(model, nav) }
        composable(Routes.WORK) { WorkScreen(model, nav) }
        composable(Routes.CHAT) { ChatListScreen(model, nav) }
        composable(Routes.MORE) { MoreScreen(model, nav) }
        composable(Routes.APPROVALS) { ApprovalsScreen(model, nav) }
        composable(Routes.PHONE) { PhoneScreen(model, onBack = if (isTab(Routes.PHONE)) null else ({ nav.popBackStack() })) }
        composable(Routes.ME) { MeScreen(model, onBack = if (isTab(Routes.ME)) null else ({ nav.popBackStack() })) }
        composable(
            "chat/{id}?title={title}",
            arguments = listOf(navArgument("title") { type = NavType.StringType; nullable = true; defaultValue = null }),
        ) { ChatSessionScreen(model, nav, it.arguments?.getString("id")!!, it.arguments?.getString("title")) }
        composable("agent/{id}") { AgentDetailScreen(model, nav, it.arguments?.getString("id")!!, activity) }
        composable("agent/{id}/run") { CallAgentScreen(model, nav, it.arguments?.getString("id")!!) }
        composable("agent/{id}/new-task") { NewTaskScreen(model, nav, it.arguments?.getString("id")!!) }
        composable(Routes.BOARD) { TaskBoardScreen(model, nav) }
        composable(Routes.SCHEDULES) { SchedulesScreen(model, nav) }
        composable(Routes.NEW_SCHEDULE) { NewScheduleScreen(model, nav) }
        composable(Routes.FREELANCE) { FreelanceScreen(nav) }
        composable("freelance/{id}") { FreelanceProjectScreen(nav, it.arguments?.getString("id")!!) }
        composable("freelance/{id}/bid") { SubmitBidScreen(nav, it.arguments?.getString("id")!!) }
        composable("task/{id}") { TaskDetailScreen(model, nav, it.arguments?.getString("id")!!) }
        composable("approval/{id}") { ApprovalDetailScreen(model, nav, it.arguments?.getString("id")!!, activity) }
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
