package space.dector.pwk

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.Card
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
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
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import space.dector.pwk.net.Notice

@Composable
internal fun CreateHuddleDialog(state: PwkUiState, onDismiss: () -> Unit, onCreate: (String) -> Unit) {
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
internal fun Feedback(text: String) {
    Text(text, Modifier.semantics { liveRegion = LiveRegionMode.Polite }, style = MaterialTheme.typography.bodyMedium)
}
