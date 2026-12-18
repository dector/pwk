package space.dector.pwk

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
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
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.darkColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.drawscope.scale
import androidx.compose.ui.graphics.drawscope.translate
import androidx.compose.ui.graphics.vector.PathParser
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.disabled
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.Font
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontVariation
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import java.util.Date
import java.util.Locale
import kotlin.math.roundToInt
import space.dector.pwk.net.ChatMessage
import space.dector.pwk.net.ChatToolCall
import space.dector.pwk.net.SessionUsage
import space.dector.pwk.net.Tone

private const val Missing = "--"
private val Green = Color(0xFF52C47B)
private val Cyan = Color(0xFF68B5D8)
private val Coral = Color(0xFFE85D4A)
private val ChatColors = darkColorScheme(
    primary = Color(0xFFD4D4D8), onPrimary = Color(0xFF18181B), secondary = Color(0xFFE59A46),
    surface = Color(0xFF161618), onSurface = Color(0xFFECECEF), onSurfaceVariant = Color(0xFF9898A0),
    surfaceContainerLow = Color(0xFF1C1C1F), surfaceContainerHigh = Color(0xFF2B2B30),
    surfaceContainerHighest = Color(0xFF35353B), outlineVariant = Color(0xFF2E2E34),
    error = Color(0xFFF28B82), errorContainer = Color(0xFF3D1714), onErrorContainer = Color(0xFFF6A69D),
)
private val Geist = FontFamily(Font(R.font.geist))
private val GeistMedium = FontFamily(Font(R.font.geist, variationSettings = FontVariation.Settings(FontVariation.weight(500))))
private val GeistMono = FontFamily(Font(R.font.geist_mono, variationSettings = FontVariation.Settings(FontVariation.weight(500))))
private val Metrophobic = FontFamily(Font(R.font.metrophobic))
private val Body = TextStyle(fontFamily = Geist, fontSize = 14.sp, lineHeight = 20.sp)
private val SmallBody = TextStyle(fontFamily = Geist, fontSize = 12.sp, lineHeight = 18.sp)
private val Label = TextStyle(fontFamily = GeistMedium, fontSize = 12.sp, lineHeight = 14.sp, letterSpacing = 0.3.sp)
private val Mono = TextStyle(fontFamily = GeistMono, fontSize = 12.sp, lineHeight = 16.sp)
private val Headline = TextStyle(fontFamily = Metrophobic, fontWeight = FontWeight.SemiBold, fontSize = 18.sp, lineHeight = 24.sp)
private val ParcelUrl = Regex("""(?<![\w./-])(?:https://)?parcel\.pwk\.dev/[A-Za-z0-9_-]+(?=$|[\s)\]>.!,;:'"`])""")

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
    MaterialTheme(colorScheme = ChatColors) {
        Column(Modifier.fillMaxSize().background(ChatColors.surface)) {
            ChatHeader(chat, onBack, onSettings)
            TaskStrip(chat)
            chat.error?.takeIf(String::isNotBlank)?.let {
                ChatWarning("Error: $it", Modifier.padding(horizontal = 16.dp, vertical = 4.dp))
            }
            ChatHistory(chat.messages, history, Modifier.weight(1f))
            ChatDock(chat, onDraft, onResolve, onTone, onSend)
        }
    }
}

@Composable
private fun ChatHeader(chat: ChatUiState, onBack: () -> Unit, onSettings: () -> Unit) {
    var menu by remember { mutableStateOf(false) }
    Row(
        Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 12.dp),
        horizontalArrangement = Arrangement.spacedBy(10.dp), verticalAlignment = Alignment.CenterVertically,
    ) {
        ChatIconButton("Back to projects", BackIcon, Modifier.chatPanel(16), onClick = onBack)
        Column(Modifier.weight(1f)) {
            Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                StatusDot(when {
                    chat.status == "failed" -> Coral
                    chat.connected -> Green
                    else -> ChatColors.outlineVariant
                })
                Text(chat.title.ifBlank { Missing }, Modifier.semantics { heading() }, color = ChatColors.onSurface,
                    style = Headline, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
            MonoText(chat.config?.project?.takeIf(String::isNotBlank)?.let { "$Missing · $it" } ?: Missing, maxLines = 1)
        }
        val percent = chat.contextUsage?.takeIf { it.contextWindow > 0 && it.tokens >= 0 }
            ?.let { it.tokens.toDouble() / it.contextWindow * 100 }
        ContextGauge(percent)
        Box {
            ChatIconButton("Chat options", MoreIcon, iconButtonSize = 24, onClick = { menu = true })
            DropdownMenu(expanded = menu, onDismissRequest = { menu = false }) {
                val connection = if (chat.connected) "Connected" else "Disconnected"
                val status = chat.status.replace('_', ' ').replaceFirstChar { it.titlecase() }.ifBlank { Missing }
                MonoText("$connection · $status", Modifier.padding(horizontal = 12.dp, vertical = 8.dp))
                ChatDivider()
                DropdownMenuItem(text = { Text("Settings") }, onClick = { menu = false; onSettings() })
            }
        }
    }
    ChatDivider()
}

@Composable
private fun ContextGauge(percent: Double?) {
    val value = percent?.let { String.format(Locale.ROOT, "%.0f%%", it) } ?: Missing
    Box(Modifier.size(40.dp).semantics(mergeDescendants = true) { contentDescription = "Context usage" },
        contentAlignment = Alignment.Center) {
        Canvas(Modifier.fillMaxSize()) {
            val diameter = 32.dp.toPx()
            val start = Offset((size.width - diameter) / 2, (size.height - diameter) / 2)
            val stroke = Stroke(width = 3.5.dp.toPx(), cap = StrokeCap.Round)
            drawCircle(ChatColors.surfaceContainerHigh, radius = diameter / 2, style = stroke)
            if (percent != null && percent > 0) {
                drawArc(Green, -90f, (percent.coerceAtMost(100.0) * 3.6).toFloat(), false,
                    start, Size(diameter, diameter), style = stroke)
            }
        }
        MonoText(value, color = ChatColors.onSurface)
    }
}

@Composable
private fun TaskStrip(chat: ChatUiState) {
    val task = if (chat.connected && chat.status == "running") {
        remember(chat.messages) {
            chat.messages.lastOrNull { it.role == "user" && it.content.isNotBlank() }
                ?.content?.replace("\n", " ")
        }
    } else null
    val quota = chat.quotaUsedPercent?.takeIf { it.isFinite() && it >= 0 }
        ?.let { "${(100 - it).coerceAtLeast(0.0).roundToInt()}% left" } ?: Missing
    Row(
        Modifier.fillMaxWidth().padding(start = 16.dp, end = 16.dp, top = 12.dp, bottom = 8.dp)
            .chatPanel(20).padding(12.dp),
        horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically,
    ) {
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Text("WORKING ON", style = Label.copy(letterSpacing = 0.6.sp), color = ChatColors.secondary)
            Text(task ?: Missing, style = SmallBody, color = ChatColors.onSurface, maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
        Text(quota, Modifier.clip(RoundedCornerShape(12.dp)).background(ChatColors.surfaceContainerHighest)
            .padding(horizontal = 8.dp, vertical = 4.dp), color = ChatColors.onSurface, style = Label)
    }
}

private class LatestMessage(var id: String?)

@Composable
private fun ChatHistory(messages: List<ChatMessage>, history: LazyListState, modifier: Modifier) {
    val atLatest by remember(history) {
        derivedStateOf { history.firstVisibleItemIndex == 0 && history.firstVisibleItemScrollOffset == 0 }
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
    val latestAssistant = remember(messages) { messages.indexOfLast { it.role.equals("assistant", ignoreCase = true) } }
    Box(modifier.fillMaxWidth()) {
        if (messages.isEmpty()) {
            MonoText("No messages yet.", Modifier.align(Alignment.Center))
        } else {
            LazyColumn(state = history, reverseLayout = true, modifier = Modifier.fillMaxSize(),
                contentPadding = PaddingValues(horizontal = 16.dp), verticalArrangement = Arrangement.Top) {
                items(messages.size, key = { index -> messages[messages.lastIndex - index].id }) { index ->
                    val original = messages.lastIndex - index
                    if (original > 0) ChatDivider()
                    ChatTurn(messages[original], number = original + 1, showMissingArtifact = original == latestAssistant)
                }
            }
            if (!atLatest) {
                TextButton(onClick = { history.requestScrollToItem(0) },
                    modifier = Modifier.align(Alignment.BottomEnd).padding(12.dp).chatPanel(16)) {
                    Text("Jump to latest")
                }
            }
        }
    }
}

@Composable
private fun ChatTurn(message: ChatMessage, number: Int, showMissingArtifact: Boolean) {
    val context = LocalContext.current
    val time = remember(message.timestamp, context) {
        if (message.timestamp > 0) android.text.format.DateFormat.getTimeFormat(context).format(Date(message.timestamp)) else Missing
    }
    val role = message.role.lowercase()
    if (role == "shell") {
        SelectionContainer {
            Row(Modifier.fillMaxWidth().padding(vertical = 16.dp), horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalAlignment = Alignment.CenterVertically) {
                StatusDot(ChatColors.onSurfaceVariant)
                MonoText("[bash] ${message.content.ifBlank { Missing }}", Modifier.weight(1f))
                MonoText(Missing, Modifier.semantics { contentDescription = "Duration unavailable" })
            }
        }
        return
    }
    val roleLabel = when (role) {
        "user" -> "You"
        "assistant" -> "Assistant"
        "tool" -> "Tool"
        "toolresult", "tool_result" -> "Tool result"
        "system" -> "System"
        else -> message.role.replaceFirstChar { it.titlecase() }.ifBlank { Missing }
    }
    val isAgent = role == "assistant"
    val isUser = role == "user"
    Column(Modifier.fillMaxWidth().padding(vertical = 16.dp), verticalArrangement = Arrangement.spacedBy(if (isUser) 6.dp else 12.dp)) {
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                MonoText(if (isAgent) "[$number]" else "[$number] $roleLabel", color = if (isUser) ChatColors.secondary else ChatColors.onSurface)
                if (isAgent) ChatIcon(AgentIcon, ChatColors.onSurface, Modifier.size(20.dp, 16.dp)
                    .semantics { contentDescription = "Assistant" })
            }
            MonoText(time)
        }
        SelectionContainer {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                if (message.content.isNotBlank() || message.thinking.isBlank() && message.toolCalls.isEmpty()) {
                    if (isUser) {
                        Box(Modifier.fillMaxWidth().drawUserRule().padding(start = 14.dp)) {
                            Text(message.content.ifBlank { Missing }, color = ChatColors.onSurface, style = Body.copy(lineHeight = 23.sp))
                        }
                    } else {
                        Text(message.content.ifBlank { Missing }, color = ChatColors.onSurface, style = Body.copy(lineHeight = 23.sp))
                    }
                }
                if (message.thinking.isNotBlank()) {
                    Column(Modifier.fillMaxWidth().chatPanel(16).padding(12.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        Text("Thinking", color = ChatColors.secondary, style = Label)
                        Text(message.thinking, color = ChatColors.onSurfaceVariant, style = SmallBody)
                    }
                }
            }
        }
        message.toolCalls.forEach { ToolTelemetry(it) }
        if (isAgent) {
            val urls = remember(message.content) { ParcelUrl.findAll(message.content).map { it.value }.distinct().toList() }
            urls.forEach { ParcelArtifact(it) }
            if (urls.isEmpty() && showMissingArtifact) ParcelArtifact(null)
        }
    }
}

@Composable
private fun ToolTelemetry(call: ChatToolCall) {
    val color = when (call.status) { "succeeded" -> Green; "failed", "error" -> Coral; else -> ChatColors.onSurfaceVariant }
    val status = when (call.status) {
        "succeeded" -> "✓ [${call.name}] succeeded"
        else -> "[${call.name.ifBlank { Missing }}] ${call.status.ifBlank { Missing }}"
    }
    SelectionContainer {
        Column(Modifier.fillMaxWidth().chatPanel(16).padding(12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                MonoText(status, Modifier.weight(1f), color)
                MonoText(Missing, Modifier.clip(RoundedCornerShape(4.dp)).background(ChatColors.surfaceContainerHighest)
                    .padding(horizontal = 8.dp, vertical = 2.dp).semantics { contentDescription = "Duration unavailable" }, ChatColors.onSurface)
            }
            MonoText(call.command?.takeIf(String::isNotBlank) ?: Missing)
            ChatDivider()
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                MonoText(Missing, Modifier.semantics { contentDescription = "Diff stats unavailable" })
                MonoText(Missing, Modifier.semantics { contentDescription = "Test counts unavailable" }, Cyan)
            }
        }
    }
}

@Composable
private fun ParcelArtifact(url: String?) {
    val handler = LocalUriHandler.current
    var openFailed by remember(url) { mutableStateOf(false) }
    Column(Modifier.fillMaxWidth().chatPanel(16).padding(12.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
            Column(Modifier.weight(1f)) {
                Text("Parcel Artifact", style = Label, color = ChatColors.onSurfaceVariant)
                MonoText(url?.removePrefix("https://") ?: Missing, color = ChatColors.onSurface, maxLines = 1)
            }
            val open: (() -> Unit)? = url?.let { link ->
                { openFailed = runCatching { handler.openUri("https://${link.removePrefix("https://")}") }.isFailure }
            }
            Text("Open", Modifier.clip(RoundedCornerShape(12.dp)).background(ChatColors.surfaceContainerHighest)
                .then(if (open == null) Modifier.semantics { disabled() } else Modifier.clickable(role = Role.Button, onClick = open))
                .padding(horizontal = 10.dp, vertical = 4.dp), style = Label,
                color = if (open == null) ChatColors.onSurfaceVariant else ChatColors.onSurface)
        }
        if (openFailed) Text("No app could open this link.", style = SmallBody, color = ChatColors.error)
    }
}

@Composable
private fun ChatDock(chat: ChatUiState, onDraft: (String) -> Unit, onResolve: (Boolean) -> Unit, onTone: (Tone) -> Unit, onSend: () -> Unit) {
    Column(Modifier.fillMaxWidth().padding(12.dp).chatPanel(20).padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
        if (chat.readOnly) {
            MonoText(if (chat.archived) "Archived · Read-only" else "Read-only")
            return@Column
        }
        chat.draftConflict?.let { conflict ->
            ChatWarning("Draft conflict: choose which version to keep.") {
                MonoText("Device: ${chat.draft.ifBlank { "(empty)" }}", maxLines = 2)
                MonoText("Server: ${conflict.text.ifBlank { "(empty)" }}", maxLines = 2)
                Row {
                    TextButton(onClick = { onResolve(true) }) { Text("Keep device") }
                    TextButton(onClick = { onResolve(false) }) { Text("Use server") }
                }
            }
        }
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
            TonePicker(chat.tone, onTone)
            val model = chat.activeModel ?: chat.config?.model?.takeIf(String::isNotBlank)
            val reasoning = chat.config?.reasoning?.takeIf(String::isNotBlank)
            val modelLabel = if (model == null && reasoning == null) Missing else "${model ?: Missing} ${reasoning ?: Missing}"
            MonoText(modelLabel, Modifier.chip(), maxLines = 1)
        }
        // DraftSync owns the value and can replace it after reconnect or conflict resolution.
        @Suppress("DEPRECATION")
        BasicTextField(chat.draft, onDraft, modifier = Modifier.fillMaxWidth().heightIn(min = 20.dp)
            .semantics { contentDescription = "Message agent" }, textStyle = Body.copy(color = ChatColors.onSurface),
            cursorBrush = SolidColor(ChatColors.primary), maxLines = 4,
            decorationBox = { input ->
                Box(Modifier.fillMaxWidth()) {
                    if (chat.draft.isEmpty()) Text("Type here...", color = ChatColors.onSurfaceVariant, style = Body)
                    input()
                }
            })
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
            ChatIconButton("Attach context", AttachIcon, iconButtonSize = 32, color = ChatColors.onSurfaceVariant)
            MonoText(usageLabel(chat.sessionUsage), Modifier.weight(1f), maxLines = 1)
            if (chat.sending) MonoText("Sending…", Modifier.semantics { liveRegion = LiveRegionMode.Polite })
            val enabled = chat.canSend && !chat.sending && chat.draftConflict == null
            ChatIconButton("Send message", SendIcon,
                Modifier.clip(CircleShape).background(if (enabled) ChatColors.primary else ChatColors.surfaceContainerHighest),
                color = if (enabled) ChatColors.onPrimary else ChatColors.onSurfaceVariant, onClick = onSend.takeIf { enabled })
        }
        chat.draftStatus?.takeIf(String::isNotBlank)?.let {
            MonoText(it, Modifier.semantics { liveRegion = LiveRegionMode.Polite }, maxLines = 2)
        }
    }
}

@Composable
private fun TonePicker(tone: Tone, onTone: (Tone) -> Unit) {
    var menu by remember { mutableStateOf(false) }
    Box {
        MonoText(tone.label, Modifier.clip(RoundedCornerShape(12.dp))
            .clickable(onClickLabel = "Change tone", role = Role.Button) { menu = true }.chip(), ChatColors.onSurface)
        DropdownMenu(expanded = menu, onDismissRequest = { menu = false }) {
            val groups = listOf("Primary" to listOf(Tone.RAW, Tone.ITERATE, Tone.TELL), "Secondary" to listOf(Tone.ASKME, Tone.ASKME_MK2))
            groups.forEachIndexed { index, (group, tones) ->
                if (index > 0) ChatDivider()
                Text(group, Modifier.padding(horizontal = 12.dp, vertical = 6.dp).semantics { heading() }, style = Label)
                tones.forEach { option ->
                    DropdownMenuItem(text = { Text(option.label) }, modifier = Modifier.semantics { selected = option == tone },
                        trailingIcon = if (option == tone) ({ Text("✓") }) else null,
                        onClick = { menu = false; if (tone != option) onTone(option) })
                }
            }
        }
    }
}

@Composable
private fun ChatWarning(text: String, modifier: Modifier = Modifier, content: @Composable () -> Unit = {}) {
    Column(modifier.fillMaxWidth().clip(RoundedCornerShape(12.dp)).background(ChatColors.errorContainer)
        .semantics { liveRegion = LiveRegionMode.Polite }.padding(8.dp)) {
        Text(text, color = ChatColors.onErrorContainer, style = SmallBody)
        content()
    }
}

@Composable
private fun ChatIconButton(
    label: String, icon: ChatGlyph, modifier: Modifier = Modifier, iconButtonSize: Int = 36,
    color: Color = ChatColors.onSurface, onClick: (() -> Unit)? = null,
) {
    Box(modifier.size(iconButtonSize.dp).then(if (onClick != null) Modifier.clickable(role = Role.Button, onClick = onClick)
        else Modifier.semantics { disabled() }).semantics { contentDescription = label }, contentAlignment = Alignment.Center) {
        ChatIcon(icon, color, Modifier.size(16.dp))
    }
}

private data class ChatGlyph(val path: String, val width: Int = 24, val height: Int = 24, val stroke: Float = 2f)
private val BackIcon = ChatGlyph("M15 19l-7-7 7-7")
private val SendIcon = ChatGlyph("M5 10l7-7m0 0l7 7m-7-7v18", stroke = 2.2f)
private val AttachIcon = ChatGlyph("M15.172 7l-6.586 6.586a2 2 0 1 0 2.828 2.828l6.414-6.414a4 4 0 0 0 -5.656 -5.656l-6.415 6.414a6 6 0 1 0 8.486 8.486L20.5 13")
private val MoreIcon = ChatGlyph("M5 12h.1m7 0h.1m7 0h.1", stroke = 3f)
private val AgentIcon = ChatGlyph("M8 1h3v1h-3z M8 2h4v1h-4z M4 3h3v1h-3z M8 3h4v1h-4z M4 4h3v1h-3z M9 4h4v1h-4z M4 5h4v1h-4z M9 5h4v1h-4z M1 6h3v1h-3z M5 6h3v1h-3z M9 6h4v1h-4z M1 7h3v1h-3z M6 7h3v1h-3z M10 7h3v1h-3z M18 7h5v1h-5z M1 8h5v1h-5z M7 8h2v1h-2z M10 8h3v1h-3z M17 8h7v1h-7z M1 9h6v1h-6z M8 9h1v1h-1z M11 9h2v1h-2z M16 9h4v1h-4z M22 9h4v1h-4z M4 10h6v1h-6z M12 10h1v1h-1z M16 10h9v1h-9z M5 11h5v1h-5z M12 11h1v1h-1z M14 11h10v1h-10z M2 12h2v1h-2z M7 12h4v1h-4z M12 12h12v1h-12z M2 13h5v1h-5z M9 13h15v1h-15z M2 14h6v1h-6z M9 14h15v1h-15z M4 15h19v1h-19z M9 16h14v1h-14z M10 17h11v1h-11z M12 18h8v1h-8z M15 19h1v1h-1z M18 19h1v1h-1z M28 19h3v1h-3z M15 20h1v1h-1z M18 20h1v1h-1z M27 20h3v1h-3z M15 21h2v1h-2z M18 21h2v1h-2z M26 21h1v1h-1z M9 22h17v1h-17z M8 23h3v1h-3z M23 23h2v1h-2z M7 24h3v1h-3z M25 24h4v1h-4z M26 25h3v1h-3z M27 26h2v1h-2z", width = 32, height = 28, stroke = 0f)

@Composable
private fun ChatIcon(glyph: ChatGlyph, color: Color, modifier: Modifier) {
    val path = remember(glyph) { PathParser().parsePathString(glyph.path).toPath() }
    Canvas(modifier) {
        val ratio = minOf(size.width / glyph.width, size.height / glyph.height)
        val origin = Offset((size.width - glyph.width * ratio) / 2, (size.height - glyph.height * ratio) / 2)
        if (ratio <= 0f) return@Canvas
        scale(ratio, ratio, pivot = Offset.Zero) {
            translate(left = origin.x / ratio, top = origin.y / ratio) {
                if (glyph.stroke == 0f) drawPath(path, color)
                else drawPath(path, color, style = Stroke(glyph.stroke, cap = StrokeCap.Round, join = StrokeJoin.Round))
            }
        }
    }
}

@Composable
private fun MonoText(text: String, modifier: Modifier = Modifier, color: Color = ChatColors.onSurfaceVariant, maxLines: Int = Int.MAX_VALUE) {
    Text(text, modifier, style = Mono, color = color, maxLines = maxLines, overflow = TextOverflow.Ellipsis)
}

@Composable
private fun StatusDot(color: Color) = Box(Modifier.size(8.dp).background(color, CircleShape))

@Composable
private fun ChatDivider() = HorizontalDivider(color = ChatColors.outlineVariant)

private fun Modifier.chatPanel(radius: Int): Modifier {
    val shape = RoundedCornerShape(radius.dp)
    return clip(shape).background(ChatColors.surfaceContainerLow).border(1.dp, ChatColors.outlineVariant, shape)
}

private fun Modifier.chip() = clip(RoundedCornerShape(12.dp)).background(ChatColors.surfaceContainerHigh)
    .padding(horizontal = 8.dp, vertical = 2.dp)

private fun Modifier.drawUserRule() = drawBehind {
    drawLine(ChatColors.secondary.copy(alpha = 0.6f), Offset(1.dp.toPx(), 0f),
        Offset(1.dp.toPx(), size.height), strokeWidth = 2.dp.toPx())
}

private fun usageLabel(usage: SessionUsage?): String {
    if (usage == null) return Missing
    val cache = usage.cacheRead?.takeIf { usage.input > 0 && it in 0..usage.input }
    val hit = cache?.let { "${(it.toDouble() / usage.input * 100).roundToInt()}%" } ?: Missing
    return "↑${compactTokens(usage.input)} ↓${compactTokens(usage.output)} ${cache?.let(::compactTokens) ?: Missing} $hit"
}

private fun compactTokens(value: Long): String {
    val (divisor, suffix) = when {
        value >= 1_000_000_000 -> 1_000_000_000.0 to "B"
        value >= 1_000_000 -> 1_000_000.0 to "M"
        value >= 1_000 -> 1_000.0 to "k"
        else -> return value.toString()
    }
    return String.format(Locale.ROOT, "%.1f", value / divisor).removeSuffix(".0") + suffix
}
