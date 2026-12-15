package com.jobshout.app.ui.screens

import androidx.compose.foundation.background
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
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.ArrowBack
import androidx.compose.material.icons.automirrored.outlined.Send
import androidx.compose.material.icons.outlined.ChatBubbleOutline
import androidx.compose.material.icons.outlined.EditNote
import androidx.compose.material.icons.outlined.ErrorOutline
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilledIconButton
import androidx.compose.material3.HorizontalDivider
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
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.navigation.NavController
import com.jobshout.app.AppModel
import com.jobshout.app.ui.EmptyState
import com.jobshout.app.ui.ErrorBanner
import com.jobshout.app.ui.Resource
import com.jobshout.app.ui.ResourceView
import com.jobshout.app.ui.Routes
import com.jobshout.app.ui.SyncFooter
import com.jobshout.kit.api.ApiError
import com.jobshout.kit.api.ChatMessage
import com.jobshout.kit.api.ChatSession
import com.jobshout.kit.api.Dates
import com.jobshout.kit.chat.ChatStreamEvent
import com.jobshout.kit.chat.ChatTurn
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import java.time.ZoneId
import java.time.format.DateTimeFormatter

/** A chat's name: the server's title from its first message, else when it started. */
fun chatTitle(s: ChatSession): String = s.title
    ?: Dates.parse(s.createdAt)?.let { "Chat · " + CHAT_DATE.format(it.atZone(ZoneId.systemDefault())) }
    ?: "New chat"

private val CHAT_DATE = DateTimeFormatter.ofPattern("d MMM, HH:mm")

/** Sessions, newest first, and New chat (which opens the new session straight away). */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun ChatListScreen(model: AppModel, nav: NavController) {
    val sessions = remember { Resource<List<ChatSession>>() }
    var creating by remember { mutableStateOf(false) }
    var createError by remember { mutableStateOf<String?>(null) }
    val scope = rememberCoroutineScope()

    suspend fun load() = sessions.load { model.api.chatSessions() }
    LaunchedEffect(Unit) { load() }

    fun newChat() = scope.launch {
        creating = true; createError = null
        try {
            val s = model.api.startChatSession(null)
            nav.navigate(Routes.chat(s.id, null))
        } catch (e: CancellationException) {
            throw e
        } catch (e: Throwable) {
            createError = ApiError.from(e).message
        } finally {
            creating = false
        }
    }

    Column(Modifier.fillMaxSize()) {
        TopAppBar(
            title = { Text("Chat") },
            actions = {
                if (creating) CircularProgressIndicator(Modifier.padding(12.dp).size(22.dp), strokeWidth = 2.dp)
                else IconButton(::newChat, Modifier.testTag("new-chat")) { Icon(Icons.Outlined.EditNote, "New chat") }
            },
        )
        createError?.let { ErrorBanner(it) }
        ResourceView(sessions, ::load) { list ->
            PullToRefreshBox(sessions.isLoading, { scope.launch { load() } }) {
                LazyColumn(Modifier.fillMaxSize()) {
                    if (list.isEmpty()) item {
                        EmptyState("No chats yet", "Start a chat to ask JobShout to run agents and answer questions.")
                        Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) {
                            Button(::newChat, enabled = !creating) { Text("Start a chat") }
                        }
                    }
                    items(list, key = { it.id }) { s ->
                        ListItem(
                            modifier = Modifier.clickable { nav.navigate(Routes.chat(s.id, s.title)) }.testTag("chat-session-row"),
                            leadingContent = { Icon(Icons.Outlined.ChatBubbleOutline, null) },
                            headlineContent = { Text(chatTitle(s), maxLines = 1, overflow = TextOverflow.Ellipsis) },
                            supportingContent = { Text(Dates.relative(Dates.parse(s.updatedAt))) },
                        )
                        HorizontalDivider(color = MaterialTheme.colorScheme.surfaceVariant)
                    }
                    item { SyncFooter(model, sessions.loadedAt) }
                }
            }
        }
    }
}

/**
 * One chat: history, the reply streaming in, and the composer. A confirmation
 * (an action that needs your OK) or a clarify question replaces the status line
 * until answered. History reloads from the server when the turn ends, so what
 * you see afterwards is what was stored.
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun ChatSessionScreen(model: AppModel, nav: NavController, sessionId: String, initialTitle: String?) {
    var messages by remember { mutableStateOf<List<ChatMessage>>(emptyList()) }
    var loaded by remember { mutableStateOf(false) }
    var loadError by remember { mutableStateOf<String?>(null) }
    var title by remember { mutableStateOf(initialTitle) }
    var draft by rememberSaveable { mutableStateOf("") }
    var turn by remember { mutableStateOf<ChatTurn?>(null) }
    var sentText by remember { mutableStateOf<String?>(null) } // shown until history has it
    var pending by remember { mutableStateOf<ChatStreamEvent?>(null) }
    var clarify by remember { mutableStateOf<ChatStreamEvent?>(null) }
    var sendError by remember { mutableStateOf<String?>(null) }
    val sending = turn != null
    val scope = rememberCoroutineScope()
    val list = rememberLazyListState()

    suspend fun loadHistory() {
        try {
            // Tool rows are the agent's working notes (raw tool output); the web
            // doesn't show them either. System rows are internal.
            messages = model.api.chatMessages(sessionId).filter { it.role == "user" || it.role == "agent" }
            loadError = null
        } catch (e: CancellationException) {
            throw e
        } catch (e: Throwable) {
            loadError = ApiError.from(e).message
        }
        loaded = true
    }

    suspend fun refreshTitle() {
        if (title != null) return
        title = runCatching { model.api.chatSessions().firstOrNull { it.id == sessionId }?.title }.getOrNull()
    }

    LaunchedEffect(sessionId) { loadHistory(); refreshTitle() }

    fun send(content: String? = null, confirmationToken: String? = null, displayContent: String? = null) {
        val text = (content ?: draft).trim()
        if (text.isEmpty() && confirmationToken == null) return
        sendError = null; pending = null; clarify = null
        sentText = displayContent ?: text.takeIf { confirmationToken == null }
        if (content == null && confirmationToken == null) draft = ""
        turn = ChatTurn.sending
        scope.launch {
            var t = ChatTurn.sending
            var titled = title != null
            try {
                model.chatStream.stream(sessionId, text.ifEmpty { " " }, confirmationToken, displayContent).collect { e ->
                    t = t.apply(e); turn = t
                    // The server names the chat when the turn starts; show it now, not after the reply.
                    if (!titled) { titled = true; launch { refreshTitle() } }
                }
                pending = t.confirmation
                clarify = t.clarify
                loadHistory()
                // The server often stores its error as the reply ("That took too long…");
                // don't say it twice.
                sendError = t.error?.takeIf { e -> messages.lastOrNull()?.content?.trim() != e.trim() }
            } catch (e: CancellationException) {
                throw e
            } catch (e: Throwable) {
                sendError = ApiError.from(e).message
                runCatching { loadHistory() }
                // If the server never stored it, give the message back so it can be resent.
                if (content == null && confirmationToken == null && draft.isEmpty()
                    && messages.none { it.role == "user" && it.content.trim() == text }) draft = text
            } finally {
                turn = null; sentText = null
            }
        }
    }

    val itemCount = messages.size + (if (sentText != null) 1 else 0) + (if (turn?.bubble != null) 1 else 0)
    LaunchedEffect(itemCount, turn?.streaming?.length) {
        if (itemCount > 0) list.animateScrollToItem(itemCount - 1)
    }

    Column(Modifier.fillMaxSize().imePadding()) {
        TopAppBar(
            title = { Text(title ?: "Chat", maxLines = 1, overflow = TextOverflow.Ellipsis) },
            navigationIcon = { IconButton({ nav.popBackStack() }) { Icon(Icons.AutoMirrored.Outlined.ArrowBack, "Back") } },
        )
        loadError?.let { ErrorBanner(it) }
        Box(Modifier.weight(1f).fillMaxWidth()) {
            when {
                !loaded -> CircularProgressIndicator(Modifier.align(Alignment.Center))
                itemCount == 0 -> EmptyState(
                    "Ask JobShout anything",
                    "Run an agent, create a task, or ask what your team is doing. Anything risky asks for your OK first.",
                    Modifier.align(Alignment.Center),
                )
                else -> LazyColumn(
                    state = list,
                    modifier = Modifier.fillMaxSize().testTag("chat-messages"),
                    contentPadding = androidx.compose.foundation.layout.PaddingValues(16.dp),
                    verticalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    items(messages, key = { it.id }) { m -> ChatBubble(m.role, m.content) }
                    sentText?.let { item(key = "sent") { ChatBubble("user", it) } }
                    turn?.bubble?.let { item(key = "streaming") { ChatBubble("agent", it, working = turn?.streaming.isNullOrEmpty()) } }
                }
            }
        }

        pending?.let { c ->
            ActionBar(MaterialTheme.colorScheme.tertiaryContainer) {
                Text(c.confirmationSummary ?: "Confirm this action", fontWeight = FontWeight.SemiBold)
                c.confirmationEffect?.let { Text(it, style = MaterialTheme.typography.bodySmall) }
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    Button({ send(confirmationToken = c.confirmationToken) }, Modifier.testTag("chat-approve")) { Text("Approve") }
                    TextButton({ pending = null }) { Text("Cancel") }
                }
            }
        }
        clarify?.let { q ->
            ActionBar(MaterialTheme.colorScheme.secondaryContainer) {
                Text(q.clarifyQuestion ?: "Choose one", fontWeight = FontWeight.SemiBold)
                q.clarifyOptions.forEach { o ->
                    OutlinedButton({ send(content = o.value, displayContent = o.label) }, Modifier.fillMaxWidth()) { Text(o.label) }
                }
            }
        }
        sendError?.let {
            Row(Modifier.padding(horizontal = 16.dp, vertical = 4.dp), verticalAlignment = Alignment.CenterVertically) {
                Icon(Icons.Outlined.ErrorOutline, null, Modifier.size(16.dp), tint = MaterialTheme.colorScheme.error)
                Spacer(Modifier.size(6.dp))
                Text(it, color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodySmall)
            }
        }

        Surface(tonalElevation = 2.dp) {
            Row(Modifier.fillMaxWidth().padding(12.dp), verticalAlignment = Alignment.Bottom) {
                OutlinedTextField(
                    draft, { draft = it },
                    Modifier.weight(1f).testTag("chat-input"),
                    placeholder = { Text("Message") },
                    enabled = !sending,
                    maxLines = 5,
                    shape = RoundedCornerShape(20.dp),
                )
                Spacer(Modifier.size(8.dp))
                FilledIconButton(
                    { send() },
                    Modifier.padding(bottom = 4.dp).testTag("chat-send"),
                    enabled = draft.isNotBlank() && !sending,
                ) {
                    if (sending) CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 2.dp)
                    else Icon(Icons.AutoMirrored.Outlined.Send, "Send")
                }
            }
        }
    }
}

@Composable
private fun ActionBar(color: androidx.compose.ui.graphics.Color, content: @Composable () -> Unit) {
    Column(
        Modifier.fillMaxWidth().background(color).padding(16.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) { content() }
}

@Composable
private fun ChatBubble(role: String, text: String, working: Boolean = false) {
    val user = role == "user"
    Row(Modifier.fillMaxWidth(), horizontalArrangement = if (user) Arrangement.End else Arrangement.Start) {
        Surface(
            color = if (user) MaterialTheme.colorScheme.primaryContainer else MaterialTheme.colorScheme.surfaceVariant,
            shape = RoundedCornerShape(16.dp),
            modifier = Modifier.widthIn(max = 320.dp).testTag(if (user) "chat-bubble-user" else "chat-bubble-agent"),
        ) {
            SelectionContainer {
                Text(
                    text,
                    Modifier.padding(horizontal = 12.dp, vertical = 9.dp),
                    color = if (working) MaterialTheme.colorScheme.onSurfaceVariant else MaterialTheme.colorScheme.onSurface,
                    fontWeight = if (working) FontWeight.Normal else null,
                    style = if (working) MaterialTheme.typography.bodyMedium else MaterialTheme.typography.bodyLarge,
                )
            }
        }
    }
}
