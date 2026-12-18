package space.dector.pwk

import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.Card
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilterChip
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.Composable
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import space.dector.pwk.net.ChatMessage
import space.dector.pwk.net.Huddle
import space.dector.pwk.net.HuddleStatus
import space.dector.pwk.net.Notice
import space.dector.pwk.net.Tone

internal enum class ArchiveFilter { Open, Archived, All }

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun HuddleScreen(
    state: PwkUiState,
    archive: ArchiveFilter,
    workdir: String?,
    project: String?,
    onArchive: (ArchiveFilter) -> Unit,
    onWorkdir: (String?) -> Unit,
    onProject: (String?) -> Unit,
    onOpen: (String) -> Unit,
    onShowCreate: (Boolean) -> Unit,
    onCreate: (String) -> Unit,
    onArchiveHuddle: (String) -> Unit,
    onRefresh: () -> Unit,
    onSettings: () -> Unit,
) {
    val workdirs = remember(state.items) {
        state.items.map { it.cwd }.filter { it.isNotBlank() }.distinct().sorted()
            .map { MenuOption(it, it) }
    }
    val projects = remember(state.items) {
        state.items.mapNotNull { item ->
            item.projectId?.takeIf { it.isNotBlank() }?.let { id ->
                MenuOption(id, item.projectName?.takeIf { it.isNotBlank() } ?: id)
            }
        }.distinctBy { it.id }.let { distinct ->
            val labels = distinct.groupingBy { it.label }.eachCount()
            distinct.map { option ->
                if (labels[option.label] == 1) option else option.copy(label = "${option.label} (${option.id})")
            }.sortedBy { it.label.lowercase() }
        }
    }
    val visible = remember(state.items, archive, workdir, project) {
        state.items.filter { item ->
            val archiveMatches = when (archive) {
                ArchiveFilter.Open -> !item.archived
                ArchiveFilter.Archived -> item.archived
                ArchiveFilter.All -> true
            }
            archiveMatches && (workdir == null || item.cwd == workdir) &&
                (project == null || item.projectId == project)
        }
    }

    if (state.showCreate) {
        CreateHuddleDialog(state, onDismiss = { onShowCreate(false) }, onCreate = onCreate)
    }
    Header("Huddles") {
        TextButton(onClick = { onShowCreate(true) }, enabled = state.serverUrl.isNotBlank()) {
            Text("New")
        }
        TextButton(onClick = onRefresh, enabled = !state.listLoading && state.serverUrl.isNotBlank()) {
            Text("Refresh")
        }
        TextButton(onClick = onSettings) { Text("Settings") }
    }
    Row(
        Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()).padding(horizontal = 12.dp),
        horizontalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        ArchiveFilter.entries.forEach { option ->
            FilterChip(selected = archive == option, onClick = { onArchive(option) }, label = { Text(option.name) })
        }
    }
    Row(
        Modifier.fillMaxWidth().padding(horizontal = 12.dp),
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        FilterMenu("Workdir", workdir, workdirs, onWorkdir, Modifier.weight(1f))
        FilterMenu("Project", project, projects, onProject, Modifier.weight(1f))
    }
    PullToRefreshBox(
        isRefreshing = state.listLoading,
        onRefresh = { if (!state.listLoading && state.serverUrl.isNotBlank()) onRefresh() },
        modifier = Modifier.fillMaxSize(),
    ) {
        LazyColumn(
            modifier = Modifier.fillMaxSize(),
            contentPadding = PaddingValues(12.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            val errors = listOfNotNull(state.serverError, state.listError, state.archiveError).distinct()
            items(errors) { error -> Feedback("Error: $error") }
            if (state.serverUrl.isBlank()) {
                item {
                    Feedback("Set a server URL to load huddles.")
                    Button(onClick = onSettings) { Text("Open server settings") }
                }
            } else if (visible.isEmpty()) {
                item {
                    when {
                        state.listLoading -> Feedback("Loading huddles…")
                        errors.isNotEmpty() -> Unit
                        state.items.isEmpty() -> Feedback("No huddles on this server.")
                        else -> Feedback("No huddles match these filters.")
                    }
                }
            }
            items(visible, key = { it.uid }) { item ->
                HuddleRow(
                    item = item,
                    status = state.huddleStatuses[item.uid],
                    archiving = item.uid in state.archivingUids,
                    onOpen = { onOpen(item.uid) },
                    onArchive = { onArchiveHuddle(item.uid) },
                )
            }
        }
    }
}

@Composable
private fun CreateHuddleDialog(state: PwkUiState, onDismiss: () -> Unit, onCreate: (String) -> Unit) {
    val (projects, paths) = remember(state.items) {
        val open = state.items.filter { !it.archived && !it.completed && it.cwd.isNotBlank() }
        val named = open.sortedByDescending { it.createdAt.removeSuffix("Z") }
            .filter { !it.projectId.isNullOrBlank() && !it.projectName.isNullOrBlank() }
            .distinctBy { it.projectId }.sortedBy { it.projectName.orEmpty().lowercase() }
        named to open.map { it.cwd }.distinct().sorted()
    }
    var expanded by remember { mutableStateOf(false) }
    var label by rememberSaveable { mutableStateOf<String?>(null) }
    var selectedPath by rememberSaveable { mutableStateOf<String?>(null) }
    var custom by rememberSaveable { mutableStateOf(false) }
    var customPath by rememberSaveable { mutableStateOf("~/") }
    val cwd = if (custom) {
        val path = customPath.trim()
        when {
            path.isEmpty() || path.startsWith('/') -> null
            path == "~" || path.startsWith("~/") -> path
            path.startsWith('~') -> null
            else -> "~/$path"
        }
    } else selectedPath

    fun select(name: String, path: String?) {
        expanded = false
        label = name
        selectedPath = path
        custom = path == null
    }

    AlertDialog(
        onDismissRequest = { if (!state.creating) onDismiss() },
        title = { Text("New huddle") },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Box {
                    OutlinedButton(
                        onClick = { expanded = true },
                        enabled = !state.creating,
                        modifier = Modifier.fillMaxWidth(),
                    ) {
                        Text(label ?: "Choose a working directory", maxLines = 1, overflow = TextOverflow.Ellipsis)
                    }
                    DropdownMenu(expanded, onDismissRequest = { expanded = false }) {
                        projects.forEach { project ->
                            val name = project.projectName.orEmpty()
                            DropdownMenuItem(
                                text = {
                                    Column {
                                        Text(name)
                                        Caption(project.cwd)
                                    }
                                },
                                onClick = { select(name, project.cwd) },
                            )
                        }
                        if (projects.isNotEmpty() && paths.isNotEmpty()) HorizontalDivider()
                        paths.forEach { path ->
                            DropdownMenuItem(text = { Text(path) }, onClick = { select(path, path) })
                        }
                        if (paths.isNotEmpty()) HorizontalDivider()
                        DropdownMenuItem(text = { Text("Other") }, onClick = { select("Other", null) })
                    }
                }
                if (custom) {
                    OutlinedTextField(
                        value = customPath,
                        onValueChange = { customPath = it },
                        label = { Text("Path relative to server home") },
                        modifier = Modifier.fillMaxWidth(),
                        enabled = !state.creating,
                        singleLine = true,
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Uri, autoCorrectEnabled = false),
                    )
                } else if (selectedPath != null && label != selectedPath) {
                    Caption(selectedPath.orEmpty())
                }
                state.createError?.let { Feedback(it) }
            }
        },
        confirmButton = {
            TextButton(onClick = { cwd?.let(onCreate) }, enabled = cwd != null && !state.creating) {
                Text(if (state.creating) "Creating…" else "Create")
            }
        },
        dismissButton = {
            TextButton(onClick = onDismiss, enabled = !state.creating) { Text("Cancel") }
        },
    )
}

@Composable
private fun HuddleRow(
    item: Huddle,
    status: HuddleStatus?,
    archiving: Boolean,
    onOpen: () -> Unit,
    onArchive: () -> Unit,
) {
    val canArchive = !item.archived && !archiving
    var menuOpen by remember(canArchive) { mutableStateOf(false) }
    Box(Modifier.fillMaxWidth()) {
        Card(Modifier.fillMaxWidth()) {
            Column(
                Modifier.fillMaxWidth().combinedClickable(
                    role = Role.Button,
                    onClick = onOpen,
                    onLongClickLabel = if (canArchive) "Show thread actions" else null,
                    onLongClick = if (canArchive) ({ menuOpen = true }) else null,
                ).padding(12.dp),
                verticalArrangement = Arrangement.spacedBy(3.dp),
            ) {
                Text(item.title.ifBlank { item.uid }, style = MaterialTheme.typography.titleMedium)
                item.projectName?.takeIf { it.isNotBlank() }?.let { Caption(it) }
                if (item.cwd.isNotBlank()) Caption(item.cwd)
                val badges = listOfNotNull(
                    status?.label,
                    "Archived".takeIf { item.archived },
                    "Archiving…".takeIf { archiving },
                    "Completed".takeIf { item.completed },
                    "Draft".takeIf { item.hasDraft },
                )
                if (badges.isNotEmpty()) Caption(badges.joinToString(" · "))
            }
        }
        DropdownMenu(expanded = menuOpen, onDismissRequest = { menuOpen = false }) {
            DropdownMenuItem(
                text = { Text("Archive") },
                onClick = {
                    menuOpen = false
                    onArchive()
                },
            )
        }
    }
}

private data class MenuOption(val id: String, val label: String)

@Composable
private fun FilterMenu(
    name: String,
    selectedId: String?,
    options: List<MenuOption>,
    onSelect: (String?) -> Unit,
    modifier: Modifier = Modifier,
) {
    var expanded by remember { mutableStateOf(false) }
    val label = options.firstOrNull { it.id == selectedId }?.label ?: selectedId ?: "Any"
    Box(modifier) {
        OutlinedButton(onClick = { expanded = true }, modifier = Modifier.fillMaxWidth()) {
            Text("$name: $label", maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
        DropdownMenu(expanded, onDismissRequest = { expanded = false }) {
            DropdownMenuItem(
                text = { Text("Any ${name.lowercase()}") },
                modifier = Modifier.semantics { selected = selectedId == null },
                onClick = {
                    expanded = false
                    onSelect(null)
                },
            )
            options.forEach { option ->
                DropdownMenuItem(
                    text = { Text(option.label) },
                    modifier = Modifier.semantics { selected = selectedId == option.id },
                    onClick = {
                        expanded = false
                        onSelect(option.id)
                    },
                )
            }
        }
    }
}

@Composable
internal fun ServerSettings(
    serverUrl: String,
    error: String?,
    onSave: (String) -> Unit,
    onAllowLocalNetwork: (() -> Unit)?,
    onBack: () -> Unit,
) {
    var url by rememberSaveable(serverUrl) { mutableStateOf(serverUrl) }
    val focus = LocalFocusManager.current
    Header("Server settings", onBack = onBack)
    Column(
        Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Text("This server can run tools. Use only a server you trust, preferably over HTTPS. Use HTTP only on a trusted network.")
        OutlinedTextField(
            value = url,
            onValueChange = { url = it },
            modifier = Modifier.fillMaxWidth(),
            label = { Text("Server URL") },
            placeholder = { Text("https://pwk.example.com") },
            singleLine = true,
            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Uri, autoCorrectEnabled = false),
            isError = error != null,
        )
        if (error != null) Feedback("Error: $error")
        Button(
            onClick = {
                focus.clearFocus()
                onSave(url.trim())
            },
            enabled = url.trim() != serverUrl || error != null,
        ) {
            Text("Save server")
        }
        if (onAllowLocalNetwork != null) {
            Caption("For direct connections to a PWK server on a trusted local network. Remote HTTPS servers don’t need this permission.")
            OutlinedButton(onClick = onAllowLocalNetwork) { Text("Allow local network access") }
        }
    }
}

@Composable
internal fun NoticeBanner(notice: Notice, remaining: Int, onOpen: () -> Unit, onDismiss: () -> Unit) {
    val kind = when (notice.type) {
        "reply_ready" -> "Reply ready"
        "run_failed" -> "Run failed"
        else -> "Huddle update"
    }
    Card(Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 4.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Column(
                Modifier.weight(1f)
                    .clickable(onClickLabel = "Open chat", role = Role.Button, onClick = onOpen)
                    .heightIn(min = 48.dp)
                    .semantics { liveRegion = LiveRegionMode.Polite }
                    .padding(horizontal = 12.dp, vertical = 6.dp),
                verticalArrangement = Arrangement.Center,
            ) {
                Text(kind, style = MaterialTheme.typography.labelLarge)
                Caption(notice.title.ifBlank { "Open chat" }, maxLines = 1)
                if (remaining > 0) Caption("+$remaining more")
            }
            TextButton(onClick = onDismiss) { Text("Dismiss") }
        }
    }
}

@Composable
internal fun ChatScreen(
    chat: ChatUiState,
    history: LazyListState,
    onBack: () -> Unit,
    onSettings: () -> Unit,
    onDraft: (String) -> Unit,
    onResolve: (Boolean) -> Unit,
    onTone: (Tone) -> Unit,
    onSend: () -> Unit,
) {
    Header(chat.title.ifBlank { "Chat" }, onBack = onBack) {
        TextButton(onClick = onSettings) { Text("Settings") }
    }
    val connection = if (chat.connected) "Connected" else "Disconnected"
    val status = chat.status.replaceFirstChar { it.titlecase() }
    Column(Modifier.fillMaxSize()) {
        Column(Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 6.dp)) {
            Caption(if (status.isBlank()) connection else "$connection · $status")
            chat.error?.takeIf { it.isNotBlank() }?.let { Feedback("Error: $it") }
        }
        ChatHistory(chat.messages, history, Modifier.weight(1f))
        HorizontalDivider()
        if (chat.archived) {
            Text("Archived · Read-only", Modifier.padding(12.dp))
        } else {
            Column(
                Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 6.dp),
                verticalArrangement = Arrangement.spacedBy(4.dp),
            ) {
                chat.draftConflict?.let { conflict -> DraftConflict(chat.draft, conflict.text, onResolve) }
                Row(
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    TonePicker(chat.tone, onTone)
                    chat.draftStatus?.takeIf { it.isNotBlank() }?.let { Caption(it, maxLines = 2) }
                }
                Row(
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalAlignment = Alignment.Bottom,
                ) {
                    OutlinedTextField(
                        value = chat.draft,
                        onValueChange = onDraft,
                        modifier = Modifier.weight(1f),
                        label = { Text("Prompt") },
                        maxLines = 4,
                    )
                    Button(
                        enabled = chat.canSend && !chat.sending && chat.draftConflict == null,
                        onClick = onSend,
                    ) { Text(if (chat.sending) "Sending…" else "Send") }
                }
            }
        }
    }
}

private class LatestMessage(var id: String?)

@Composable
private fun ChatHistory(messages: List<ChatMessage>, history: LazyListState, modifier: Modifier) {
    val atLatest by remember(history) {
        derivedStateOf {
            history.firstVisibleItemIndex == 0 && history.firstVisibleItemScrollOffset == 0
        }
    }
    val latestId = messages.lastOrNull()?.id
    val displayed = remember { LatestMessage(latestId) }
    if (displayed.id != latestId) {
        // Sample the old layout. Stable keys preserve the reader's anchor otherwise.
        val follow = atLatest && !history.isScrollInProgress
        SideEffect {
            displayed.id = latestId
            if (follow && latestId != null) history.requestScrollToItem(0)
        }
    }
    Box(modifier.fillMaxWidth()) {
        if (messages.isEmpty()) {
            Text("No messages yet.", Modifier.align(Alignment.Center), color = MaterialTheme.colorScheme.onSurfaceVariant)
        } else {
            LazyColumn(
                state = history,
                reverseLayout = true,
                modifier = Modifier.fillMaxSize(),
                contentPadding = PaddingValues(12.dp),
                verticalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                items(
                    count = messages.size,
                    key = { index -> messages[messages.lastIndex - index].id },
                ) { index -> MessageCard(messages[messages.lastIndex - index]) }
            }
            if (!atLatest) {
                Button(
                    onClick = { history.requestScrollToItem(0) },
                    modifier = Modifier.align(Alignment.BottomEnd).padding(12.dp),
                ) { Text("Jump to latest") }
            }
        }
    }
}

@Composable
private fun MessageCard(message: ChatMessage) {
    val role = when (message.role.lowercase()) {
        "user" -> "You"
        "assistant" -> "Assistant"
        "tool" -> "Tool"
        "shell" -> "Shell"
        "toolresult", "tool_result" -> "Tool result"
        "system" -> "System"
        else -> message.role.replaceFirstChar { it.titlecase() }.ifBlank { "Message" }
    }
    Card(Modifier.fillMaxWidth()) {
        SelectionContainer {
            Column(Modifier.fillMaxWidth().padding(12.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                Text(role, style = MaterialTheme.typography.labelLarge)
                if (message.thinking.isNotBlank()) Caption("Thinking\n${message.thinking}")
                if (message.toolCalls.isNotEmpty()) Caption("Tools: ${message.toolCalls.joinToString()}")
                if (message.content.isNotBlank()) Text(message.content)
            }
        }
    }
}

@Composable
private fun DraftConflict(device: String, server: String, onResolve: (Boolean) -> Unit) {
    Card(Modifier.fillMaxWidth()) {
        Column(Modifier.padding(8.dp)) {
            Feedback("Draft conflict: choose which version to keep.")
            Caption("Device: ${device.ifBlank { "(empty)" }}", maxLines = 2)
            Caption("Server: ${server.ifBlank { "(empty)" }}", maxLines = 2)
            Row(horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                TextButton(onClick = { onResolve(true) }) { Text("Keep device") }
                TextButton(onClick = { onResolve(false) }) { Text("Use server") }
            }
        }
    }
}

@Composable
private fun TonePicker(active: Tone, onTone: (Tone) -> Unit) {
    var expanded by remember { mutableStateOf(false) }
    val groups = listOf(
        "Primary" to listOf(Tone.RAW, Tone.ITERATE, Tone.TELL),
        "Secondary" to listOf(Tone.ASKME, Tone.ASKME_MK2),
    )
    Box {
        OutlinedButton(onClick = { expanded = true }) { Text("Tone: ${active.label}") }
        DropdownMenu(expanded, onDismissRequest = { expanded = false }) {
            groups.forEachIndexed { index, (group, tones) ->
                if (index != 0) HorizontalDivider()
                Text(
                    group,
                    Modifier.padding(horizontal = 12.dp, vertical = 6.dp).semantics { heading() },
                    style = MaterialTheme.typography.labelMedium,
                )
                tones.forEach { tone ->
                    DropdownMenuItem(
                        text = { Text(tone.label) },
                        trailingIcon = if (tone == active) ({ Text("✓") }) else null,
                        modifier = Modifier.semantics { selected = tone == active },
                        onClick = {
                            expanded = false
                            if (tone != active) onTone(tone)
                        },
                    )
                }
            }
        }
    }
}

@Composable
private fun Header(title: String, onBack: (() -> Unit)? = null, actions: @Composable () -> Unit = {}) {
    Row(
        Modifier.fillMaxWidth().padding(horizontal = 8.dp, vertical = 2.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        if (onBack != null) TextButton(onClick = onBack) { Text("Back") }
        Text(
            title,
            Modifier.weight(1f).padding(horizontal = 4.dp).semantics { heading() },
            style = MaterialTheme.typography.titleLarge,
            maxLines = 2,
            overflow = TextOverflow.Ellipsis,
        )
        actions()
    }
}

@Composable
private fun Caption(text: String, maxLines: Int = Int.MAX_VALUE) {
    Text(
        text,
        color = MaterialTheme.colorScheme.onSurfaceVariant,
        style = MaterialTheme.typography.bodySmall,
        maxLines = maxLines,
        overflow = TextOverflow.Ellipsis,
    )
}

@Composable
private fun Feedback(text: String) {
    Text(text, Modifier.semantics { liveRegion = LiveRegionMode.Polite }, style = MaterialTheme.typography.bodyMedium)
}
