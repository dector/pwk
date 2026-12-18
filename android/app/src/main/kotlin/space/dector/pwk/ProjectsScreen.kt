package space.dector.pwk

import androidx.compose.foundation.background
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.gestures.detectTapGestures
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
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilterChip
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.IconButtonDefaults
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.graphics.vector.PathParser
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.onLongClick
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import space.dector.pwk.net.Huddle
import space.dector.pwk.net.HuddleStatus

internal enum class ArchiveFilter { Open, Archived, All }

private const val Missing = "--"
private const val ChatPreviewLimit = 3
private val TerminalGreen = Color(0xFF52C47B)
private val TerminalCoral = Color(0xFFE85D4A)
private val ProjectsColors = darkColorScheme(
    primary = Color(0xFFD4D4D8),
    onPrimary = Color(0xFF18181B),
    secondaryContainer = Color(0xFF35353B),
    onSecondaryContainer = Color(0xFFECECEF),
    surface = Color(0xFF161618),
    surfaceContainerLow = Color(0xFF1C1C1F),
    surfaceContainer = Color(0xFF222226),
    surfaceContainerHigh = Color(0xFF2B2B30),
    surfaceContainerHighest = Color(0xFF35353B),
    onSurface = Color(0xFFECECEF),
    onSurfaceVariant = Color(0xFF9898A0),
    outline = Color(0xFF5C5C64),
    outlineVariant = Color(0xFF2E2E34),
    errorContainer = Color(0xFF3D1714),
    onErrorContainer = Color(0xFFF6A69D),
)

// A project can contain chats from more than one directory. Unassigned chats group by directory.
private fun Huddle.projectKey(): String = projectId?.takeIf { it.isNotBlank() }?.let { "project:$it" } ?: "cwd:$cwd"

private data class ProjectGroup(val key: String, val chats: List<Huddle>) {
    val name: String = chats.firstNotNullOfOrNull { it.projectName?.takeIf(String::isNotBlank) }
        ?: chats.first().let { it.projectId?.takeIf(String::isNotBlank) ?: it.cwd.ifBlank { Missing } }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun ProjectsScreen(
    state: PwkUiState,
    archive: ArchiveFilter,
    workdir: String?,
    project: String?,
    openProject: String?,
    listState: LazyListState,
    onProjectChats: (String?) -> Unit,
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
    var selectedUid by rememberSaveable(archive, workdir, project) { mutableStateOf<String?>(null) }
    var pinnedUid by rememberSaveable(archive, workdir, project) { mutableStateOf<String?>(null) }
    val automatic = visible.firstOrNull { state.huddleStatuses[it.uid] == HuddleStatus.Running }
        ?: visible.firstOrNull()
    val selected = visible.firstOrNull { it.uid == selectedUid }
    val expanded = selected ?: automatic
    val expandedProject = expanded?.projectKey()
    // Keep the original featured slot and project order when the user expands a row in place.
    val pinned = if (selected == null) automatic else visible.firstOrNull { it.uid == pinnedUid }
    val pinnedProject = pinned?.projectKey()
    val groups = remember(visible, pinnedProject) {
        visible.groupBy(Huddle::projectKey).map { (key, chats) -> ProjectGroup(key, chats) }
            .sortedBy { it.key != pinnedProject }
    }
    val opened = groups.firstOrNull { it.key == openProject }
    val canRefresh = !state.listLoading && state.serverUrl.isNotBlank()
    var showFilters by rememberSaveable { mutableStateOf(false) }

    MaterialTheme(colorScheme = ProjectsColors) {
        if (state.showCreate) {
            CreateHuddleDialog(state, onDismiss = { onShowCreate(false) }, onCreate = onCreate)
        }
        if (showFilters) {
            ProjectFilters(
                items = state.items,
                archive = archive,
                workdir = workdir,
                project = project,
                onArchive = onArchive,
                onWorkdir = onWorkdir,
                onProject = onProject,
                onDismiss = { showFilters = false },
            )
        }
        Surface(Modifier.fillMaxSize()) {
            Column(Modifier.fillMaxSize(), horizontalAlignment = Alignment.CenterHorizontally) {
                if (openProject != null) {
                    Row(
                        Modifier.widthIn(max = 448.dp).fillMaxWidth().padding(horizontal = 8.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        TextButton(onClick = { onProjectChats(null) }) { Text("Back") }
                        Text(
                            opened?.name ?: "Project chats",
                            Modifier.weight(1f).semantics { heading() },
                            fontSize = 18.sp,
                            fontWeight = FontWeight.SemiBold,
                        )
                    }
                }
                PullToRefreshBox(
                    isRefreshing = state.listLoading,
                    onRefresh = { if (canRefresh) onRefresh() },
                    modifier = Modifier.weight(1f).widthIn(max = 448.dp).fillMaxWidth(),
                ) {
                    LazyColumn(
                        state = listState,
                        modifier = Modifier.fillMaxSize(),
                        contentPadding = PaddingValues(16.dp),
                        verticalArrangement = Arrangement.spacedBy(if (openProject == null) 16.dp else 8.dp),
                    ) {
                        val errors = listOfNotNull(state.serverError, state.listError, state.archiveError).distinct()
                        items(errors) { error -> Feedback("Error: $error") }
                        when {
                            state.serverUrl.isBlank() -> item {
                                Feedback("Set a server URL to load projects.")
                                Button(onClick = onSettings) { Text("Open server settings") }
                            }
                            openProject != null -> {
                                val chats = opened?.chats.orEmpty()
                                if (chats.isEmpty() && errors.isEmpty()) item {
                                    Feedback(if (state.listLoading) "Loading chats…" else "No chats match these filters in this project.")
                                }
                                items(chats, key = { it.uid }) { chat ->
                                    ProjectChatRow(chat, state, onOpen, onArchiveHuddle, showPath = true, fullTitle = true)
                                }
                            }
                            groups.isEmpty() && errors.isEmpty() -> item {
                                Feedback(when {
                                    state.listLoading -> "Loading projects…"
                                    state.items.isEmpty() -> "No huddles on this server."
                                    else -> "No huddles match these filters."
                                })
                            }
                            else -> items(groups, key = { it.key }) { group ->
                                ProjectCard(
                                    group = group,
                                    expandedUid = expanded?.uid,
                                    pinned = pinned?.takeIf { group.key == pinnedProject },
                                    state = state,
                                    onOpen = onOpen,
                                    onExpand = { uid ->
                                        if (selected == null) pinnedUid = automatic?.uid
                                        selectedUid = uid
                                    },
                                    onArchive = onArchiveHuddle,
                                    onChats = { onProjectChats(group.key) },
                                )
                            }
                        }
                    }
                }
                ProjectsBar(
                    onActiveChat = automatic?.let { { onOpen(it.uid) } },
                    onChats = expandedProject?.let { { onProjectChats(it) } },
                    onNew = { onShowCreate(true) },
                    onFilters = { showFilters = true },
                    onSettings = onSettings,
                    onRefresh = onRefresh,
                    canCreate = state.serverUrl.isNotBlank(),
                    canRefresh = canRefresh,
                )
            }
        }
    }
}

@Composable
private fun ProjectCard(
    group: ProjectGroup,
    expandedUid: String?,
    pinned: Huddle?,
    state: PwkUiState,
    onOpen: (String) -> Unit,
    onExpand: (String) -> Unit,
    onArchive: (String) -> Unit,
    onChats: () -> Unit,
) {
    val colors = MaterialTheme.colorScheme
    val path = pinned?.cwd ?: group.chats.first().cwd
    val statuses = group.chats.mapNotNull { state.huddleStatuses[it.uid] }
    val (dot, description) = when {
        HuddleStatus.Blocked in statuses -> TerminalCoral to "Has blocked chats"
        HuddleStatus.Running in statuses -> TerminalGreen to "Has running chats"
        else -> colors.outline to ""
    }
    Surface(
        shape = RoundedCornerShape(20.dp),
        color = colors.surfaceContainerLow,
        border = BorderStroke(1.dp, colors.outlineVariant),
    ) {
        Column(Modifier.fillMaxWidth().padding(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Column {
                Row(
                    Modifier.fillMaxWidth()
                        .clickable(role = Role.Button, onClickLabel = "Show project chats", onClick = onChats)
                        .semantics { if (description.isNotEmpty()) stateDescription = description }
                        .padding(bottom = 8.dp),
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Box(Modifier.size(10.dp).background(dot, CircleShape))
                    Text(
                        group.name, Modifier.weight(1f).semantics { heading() },
                        fontSize = 18.sp, fontWeight = FontWeight.SemiBold, lineHeight = 24.sp,
                        maxLines = 1, overflow = TextOverflow.Ellipsis,
                    )
                    ConsoleText(path.ifBlank { Missing }, colors.onSurfaceVariant, Modifier.widthIn(max = 144.dp))
                }
                HorizontalDivider(color = colors.outlineVariant)
            }
            val expandedChat = group.chats.firstOrNull { it.uid == expandedUid }
            val limit = ChatPreviewLimit + if (expandedChat != null) 1 else 0
            val leading = (listOfNotNull(pinned) + group.chats.filter { it.uid != pinned?.uid }).take(limit)
            // A refresh can move the selected chat below the preview cutoff.
            val previews = if (expandedChat != null && expandedChat !in leading) {
                leading.dropLast(1) + expandedChat
            } else leading
            for (chat in previews) {
                key(chat.uid) {
                    if (chat.uid == expandedUid) {
                        FeaturedChat(chat, state, group.chats.size, onOpen, onArchive, onChats, showPath = chat.cwd != path)
                    } else {
                        ProjectChatRow(chat, state, onOpen, onArchive, showPath = chat.cwd != path, onExpand = onExpand)
                    }
                }
            }
            if (expandedChat == null && group.chats.size > previews.size) {
                ChatAction(chatCount(group.chats.size), onChats, modifier = Modifier.align(Alignment.End))
            }
        }
    }
}

@Composable
private fun FeaturedChat(
    chat: Huddle,
    state: PwkUiState,
    count: Int,
    onOpen: (String) -> Unit,
    onArchive: (String) -> Unit,
    onChats: () -> Unit,
    showPath: Boolean,
) {
    val colors = MaterialTheme.colorScheme
    val badges = chatBadges(chat, state)
    ChatRowSurface(chat, state, colors.surfaceContainer, onArchive, PaddingValues(14.dp), gap = 12) {
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
            ConsoleText(chat.title.ifBlank { chat.uid }, colors.onSurface, Modifier.weight(1f), large = true)
            Box(Modifier.background(colors.surfaceContainerHighest, RoundedCornerShape(12.dp))
                .semantics { stateDescription = "Context usage unavailable" }.padding(horizontal = 8.dp, vertical = 2.dp)) {
                ConsoleText(Missing, TerminalGreen)
            }
        }
        Text(Missing, Modifier.semantics { stateDescription = "Chat summary unavailable" },
            color = colors.onSurfaceVariant, fontSize = 12.sp, lineHeight = 18.sp)
        if (badges.isNotEmpty()) ConsoleText(badges, colors.onSurfaceVariant, maxLines = Int.MAX_VALUE)
        if (showPath) ConsoleText(chat.cwd.ifBlank { Missing }, colors.onSurfaceVariant, maxLines = Int.MAX_VALUE)
        Row(
            Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(6.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            ConsoleText("$Missing · $Missing", colors.onSurfaceVariant, Modifier.weight(1f)
                .semantics { stateDescription = "Git and tool details unavailable" })
            ChatAction(chatCount(count), onChats)
            ChatAction("Open", { onOpen(chat.uid) }, primary = true)
        }
    }
}

private fun chatCount(count: Int) = if (count == 1) "1 Chat" else "$count Chats"

@Composable
private fun ProjectChatRow(
    chat: Huddle,
    state: PwkUiState,
    onOpen: (String) -> Unit,
    onArchive: (String) -> Unit,
    showPath: Boolean,
    fullTitle: Boolean = false,
    onExpand: ((String) -> Unit)? = null,
) {
    val colors = MaterialTheme.colorScheme
    val blocked = state.huddleStatuses[chat.uid] == HuddleStatus.Blocked
    val muted = if (blocked) colors.onErrorContainer else colors.onSurfaceVariant
    val background = if (blocked) colors.errorContainer.copy(alpha = 0.5f) else colors.surfaceContainerLow
    val badges = chatBadges(chat, state)
    ChatRowSurface(
        chat, state, background, onArchive, PaddingValues(horizontal = 12.dp, vertical = 10.dp),
        onClick = { (onExpand ?: onOpen)(chat.uid) },
        clickLabel = if (onExpand == null) "Open chat" else "Expand chat",
    ) {
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
            Column(Modifier.weight(1f)) {
                ConsoleText(chat.title.ifBlank { chat.uid }, colors.onSurface, maxLines = if (fullTitle) Int.MAX_VALUE else 1)
                val details = if (badges.isEmpty()) "$Missing · $Missing · $Missing" else "$badges · $Missing · $Missing"
                ConsoleText(details, muted,
                    Modifier.semantics { stateDescription = "Git and last activity details unavailable" },
                    maxLines = Int.MAX_VALUE)
                if (showPath) ConsoleText(chat.cwd.ifBlank { Missing }, muted, maxLines = Int.MAX_VALUE)
            }
            ConsoleText(Missing, muted, Modifier.semantics { stateDescription = "Context usage unavailable" })
        }
    }
}

private fun chatBadges(chat: Huddle, state: PwkUiState): String = listOfNotNull(
    state.huddleStatuses[chat.uid]?.label,
    "Archived".takeIf { chat.archived },
    "Archiving…".takeIf { chat.uid in state.archivingUids },
    "Completed".takeIf { chat.completed },
    "Draft".takeIf { chat.hasDraft },
).joinToString(" · ")

@Composable
private fun ChatRowSurface(
    chat: Huddle,
    state: PwkUiState,
    background: Color,
    onArchive: (String) -> Unit,
    padding: PaddingValues,
    gap: Int = 0,
    onClick: (() -> Unit)? = null,
    clickLabel: String? = null,
    content: @Composable () -> Unit,
) {
    val canArchive = !chat.archived && chat.uid !in state.archivingUids
    var menuOpen by remember(canArchive) { mutableStateOf(false) }
    val shape = RoundedCornerShape(16.dp)
    val actionsLabel = "Show thread actions"
    val interaction = when {
        onClick != null -> Modifier.combinedClickable(
            role = Role.Button,
            onClickLabel = clickLabel,
            onClick = onClick,
            onLongClickLabel = if (canArchive) actionsLabel else null,
            onLongClick = if (canArchive) ({ menuOpen = true }) else null,
        )
        canArchive -> Modifier.pointerInput(chat.uid) {
            detectTapGestures(onLongPress = { menuOpen = true })
        }.semantics {
            onLongClick(label = actionsLabel) {
                menuOpen = true
                true
            }
        }
        else -> Modifier
    }
    Box(Modifier.fillMaxWidth()) {
        Column(
            Modifier.fillMaxWidth().clip(shape).background(background).then(interaction).padding(padding),
            verticalArrangement = Arrangement.spacedBy(gap.dp),
        ) { content() }
        if (canArchive) DropdownMenu(expanded = menuOpen, onDismissRequest = { menuOpen = false }) {
            DropdownMenuItem(text = { Text("Archive") }, onClick = {
                menuOpen = false
                onArchive(chat.uid)
            })
        }
    }
}

@Composable
private fun ConsoleText(
    text: String,
    color: Color,
    modifier: Modifier = Modifier,
    maxLines: Int = 1,
    large: Boolean = false,
) {
    Text(
        text, modifier, color = color, fontFamily = FontFamily.Monospace,
        fontSize = if (large) 13.sp else 12.sp, lineHeight = if (large) 20.sp else 16.sp,
        fontWeight = if (large) FontWeight.Normal else FontWeight.Medium, letterSpacing = 0.sp,
        maxLines = maxLines, overflow = TextOverflow.Ellipsis,
    )
}

@Composable
private fun ChatAction(label: String, onClick: () -> Unit, modifier: Modifier = Modifier, primary: Boolean = false) {
    val colors = MaterialTheme.colorScheme
    Box(
        modifier.heightIn(min = 32.dp).clip(RoundedCornerShape(12.dp))
            .background(if (primary) colors.primary else colors.surfaceContainerHigh)
            .clickable(role = Role.Button, onClick = onClick).padding(horizontal = 10.dp, vertical = 4.dp),
        contentAlignment = Alignment.Center,
    ) {
        Text(label, color = if (primary) colors.onPrimary else colors.onSurface,
            fontSize = 12.sp, fontWeight = FontWeight.Medium, lineHeight = 14.sp)
    }
}

@Composable
private fun ProjectsBar(
    onActiveChat: (() -> Unit)?,
    onChats: (() -> Unit)?,
    onNew: () -> Unit,
    onFilters: () -> Unit,
    onSettings: () -> Unit,
    onRefresh: () -> Unit,
    canCreate: Boolean,
    canRefresh: Boolean,
) {
    val colors = MaterialTheme.colorScheme
    var menuOpen by remember { mutableStateOf(false) }
    Column(Modifier.widthIn(max = 448.dp).fillMaxWidth().background(colors.surfaceContainerHigh)) {
        HorizontalDivider(color = colors.outlineVariant)
        Row(
            Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 12.dp),
            horizontalArrangement = Arrangement.SpaceBetween,
            verticalAlignment = Alignment.CenterVertically,
        ) {
            val iconColors = IconButtonDefaults.iconButtonColors(contentColor = colors.onSurfaceVariant)
            Row {
                IconButton(onClick = { onActiveChat?.invoke() }, enabled = onActiveChat != null, colors = iconColors) {
                    Icon(TerminalIcon, "Active session")
                }
                IconButton(onClick = { onChats?.invoke() }, enabled = onChats != null, colors = iconColors) {
                    Icon(ChatsIcon, "Chats")
                }
                IconButton(onClick = {}, enabled = false, colors = iconColors) {
                    Icon(TelemetryIcon, "Telemetry unavailable")
                }
            }
            Row(verticalAlignment = Alignment.CenterVertically) {
                Box {
                    IconButton(onClick = { menuOpen = true }, colors = iconColors) { Icon(MoreIcon, "More project actions") }
                    DropdownMenu(expanded = menuOpen, onDismissRequest = { menuOpen = false }) {
                        DropdownMenuItem(text = { Text("Filters") }, onClick = {
                            menuOpen = false
                            onFilters()
                        })
                        DropdownMenuItem(text = { Text("Refresh") }, enabled = canRefresh, onClick = {
                            menuOpen = false
                            onRefresh()
                        })
                        DropdownMenuItem(text = { Text("Settings") }, onClick = {
                            menuOpen = false
                            onSettings()
                        })
                    }
                }
                Surface(
                    onClick = onNew, enabled = canCreate, modifier = Modifier.size(48.dp),
                    shape = RoundedCornerShape(20.dp),
                    color = if (canCreate) colors.primary else colors.surfaceContainerHighest,
                    contentColor = if (canCreate) colors.onPrimary else colors.onSurfaceVariant,
                    shadowElevation = if (canCreate) 3.dp else 0.dp,
                ) {
                    Box(contentAlignment = Alignment.Center) { Icon(NewIcon, "New session") }
                }
            }
        }
    }
}

@Composable
private fun ProjectFilters(
    items: List<Huddle>,
    archive: ArchiveFilter,
    workdir: String?,
    project: String?,
    onArchive: (ArchiveFilter) -> Unit,
    onWorkdir: (String?) -> Unit,
    onProject: (String?) -> Unit,
    onDismiss: () -> Unit,
) {
    val workdirs = remember(items) {
        items.map { it.cwd }.filter { it.isNotBlank() }.distinct().sorted().map { MenuOption(it, it) }
    }
    val projects = remember(items) {
        val distinct = items.mapNotNull { item ->
            item.projectId?.takeIf { it.isNotBlank() }?.let { id ->
                MenuOption(id, item.projectName?.takeIf { it.isNotBlank() } ?: id)
            }
        }.distinctBy { it.id }
        val labels = distinct.groupingBy { it.label }.eachCount()
        distinct.map { option ->
            if (labels[option.label] == 1) option else option.copy(label = "${option.label} (${option.id})")
        }.sortedBy { it.label.lowercase() }
    }
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text("Filters") },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Row(Modifier.horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    ArchiveFilter.entries.forEach { option ->
                        FilterChip(selected = archive == option, onClick = { onArchive(option) }, label = { Text(option.name) })
                    }
                }
                FilterMenu("Workdir", workdir, workdirs, onWorkdir)
                FilterMenu("Project", project, projects, onProject)
            }
        },
        confirmButton = { TextButton(onClick = onDismiss) { Text("Done") } },
    )
}

private data class MenuOption(val id: String, val label: String)

@Composable
private fun FilterMenu(name: String, selectedId: String?, options: List<MenuOption>, onSelect: (String?) -> Unit) {
    var expanded by remember { mutableStateOf(false) }
    val label = options.firstOrNull { it.id == selectedId }?.label ?: selectedId ?: "Any"
    Box {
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

private fun barIcon(name: String, path: String, size: Int = 20, stroke: Float = 2f): ImageVector =
    ImageVector.Builder(name, size.dp, size.dp, 24f, 24f)
        .addPath(
            pathData = PathParser().parsePathString(path).toNodes(),
            fill = null, stroke = SolidColor(Color.Black), strokeLineWidth = stroke,
            strokeLineCap = StrokeCap.Round, strokeLineJoin = StrokeJoin.Round,
        ).build()

private val TerminalIcon = barIcon(
    "Terminal", "M8 9l3 3 -3 3m5 0h3M5 20h14a2 2 0 0 0 2 -2V6a2 2 0 0 0 -2 -2H5a2 2 0 0 0 -2 2v12a2 2 0 0 0 2 2z",
)
private val ChatsIcon = barIcon(
    "Chats", "M8 10h.01M12 10h.01M16 10h.01M9 16H5a2 2 0 0 1 -2 -2V6a2 2 0 0 1 2 -2h14a2 2 0 0 1 2 2v8a2 2 0 0 1 -2 2h-5l-5 5v-5z",
)
private val TelemetryIcon = barIcon("Telemetry", "M13 10V3L4 14h7v7l9-11h-7z")
private val NewIcon = barIcon("New", "M12 4v16m8-8H4", size = 24, stroke = 2.2f)
private val MoreIcon = barIcon("More", "M12 5h.01M12 12h.01M12 19h.01", stroke = 3f)
