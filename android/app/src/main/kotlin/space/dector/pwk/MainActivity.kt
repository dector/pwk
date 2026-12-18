package space.dector.pwk

import android.Manifest.permission.ACCESS_LOCAL_NETWORK
import android.content.Context
import android.content.pm.PackageManager
import android.os.Build
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.SystemBarStyle
import androidx.activity.compose.BackHandler
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.darkColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.saveable.rememberSaveableStateHolder
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LifecycleEventEffect
import androidx.lifecycle.compose.LifecycleStartEffect
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewmodel.compose.viewModel

class MainActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge(
            statusBarStyle = SystemBarStyle.dark(android.graphics.Color.TRANSPARENT),
            navigationBarStyle = SystemBarStyle.dark(android.graphics.Color.TRANSPARENT),
        )
        setContent {
            MaterialTheme(colorScheme = Graphite) { PwkApp() }
        }
    }
}

@Composable
private fun PwkApp(model: PwkViewModel = viewModel()) {
    val state by model.state.collectAsStateWithLifecycle()
    val context = LocalContext.current
    var permissionMissing by remember(context) { mutableStateOf(isLocalNetworkPermissionMissing(context)) }

    fun updateLocalNetworkPermission() {
        val wasMissing = permissionMissing
        permissionMissing = isLocalNetworkPermissionMissing(context)
        if (wasMissing && !permissionMissing) model.refresh()
    }

    val requestLocalNetwork = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) {
        updateLocalNetworkPermission()
    }
    fun allowLocalNetwork() {
        if (isLocalNetworkPermissionMissing(context)) {
            requestLocalNetwork.launch(ACCESS_LOCAL_NETWORK)
        } else {
            updateLocalNetworkPermission()
        }
    }

    LifecycleStartEffect(model, context) {
        permissionMissing = isLocalNetworkPermissionMissing(context)
        model.setForeground(true)
        onStopOrDispose { model.setForeground(false) }
    }
    LifecycleEventEffect(Lifecycle.Event.ON_RESUME) { updateLocalNetworkPermission() }

    var settings by rememberSaveable { mutableStateOf(false) }
    var archive by rememberSaveable { mutableStateOf(ArchiveFilter.Open) }
    var workdir by rememberSaveable { mutableStateOf<String?>(null) }
    var project by rememberSaveable { mutableStateOf<String?>(null) }
    var openProject by rememberSaveable(state.serverUrl) { mutableStateOf<String?>(null) }
    val projectsState = key(state.serverUrl) { rememberSaveableStateHolder() }
    val projectsScroll = key(state.serverUrl) { rememberLazyListState() }
    val projectChatsScroll = key(openProject) { rememberLazyListState() }
    val chat = state.chat
    val history = key(chat?.uid) { rememberLazyListState() }

    BackHandler(enabled = settings || chat != null || openProject != null) {
        when {
            settings -> settings = false
            chat != null -> model.closeHuddle()
            else -> openProject = null
        }
    }

    Surface(Modifier.fillMaxSize(), color = MaterialTheme.colorScheme.background) {
        Column(Modifier.fillMaxSize().safeDrawingPadding().imePadding()) {
            if (settings) {
                ServerSettings(
                    serverUrl = state.serverUrl,
                    error = state.serverError,
                    onSave = model::saveServer,
                    onAllowLocalNetwork = if (permissionMissing) ::allowLocalNetwork else null,
                    onBack = { settings = false },
                )
            } else {
                val notice = state.notices.firstOrNull()
                if (notice != null) {
                    NoticeBanner(
                        notice = notice,
                        remaining = state.notices.size - 1,
                        onOpen = {
                            if (chat?.uid != notice.huddleUid) model.openHuddle(notice.huddleUid)
                            model.dismissNotice(notice.id)
                        },
                        onDismiss = { model.dismissNotice(notice.id) },
                    )
                }
                if (chat == null) {
                    projectsState.SaveableStateProvider("projects") {
                        ProjectsScreen(
                            state = state,
                            archive = archive,
                            workdir = workdir,
                            project = project,
                            openProject = openProject,
                            listState = if (openProject == null) projectsScroll else projectChatsScroll,
                            onProjectChats = { openProject = it },
                            onArchive = { archive = it },
                            onWorkdir = { workdir = it },
                            onProject = { project = it },
                            onOpen = model::openHuddle,
                            onShowCreate = model::showCreateHuddle,
                            onCreate = model::createHuddle,
                            onArchiveHuddle = model::archiveHuddle,
                            onRefresh = model::refresh,
                            onSettings = { settings = true },
                        )
                    }
                } else {
                    key(chat.uid) {
                        ChatScreen(
                            chat = chat,
                            history = history,
                            onBack = model::closeHuddle,
                            onSettings = { settings = true },
                            onDraft = model::editDraft,
                            onResolve = model::resolveDraft,
                            onTone = model::chooseTone,
                            onSend = model::sendPrompt,
                        )
                    }
                }
            }
        }
    }
}

private fun isLocalNetworkPermissionMissing(context: Context): Boolean =
    Build.VERSION.SDK_INT >= Build.VERSION_CODES.CINNAMON_BUN &&
        context.checkSelfPermission(ACCESS_LOCAL_NETWORK) != PackageManager.PERMISSION_GRANTED

private val Graphite = darkColorScheme(
    primary = Color(0xFFE0E0E0),
    onPrimary = Color(0xFF202020),
    primaryContainer = Color(0xFF383838),
    onPrimaryContainer = Color(0xFFF4F4F4),
    secondaryContainer = Color(0xFF383838),
    onSecondaryContainer = Color(0xFFF4F4F4),
    background = Color(0xFF151515),
    onBackground = Color(0xFFF4F4F4),
    surface = Color(0xFF1E1E1E),
    onSurface = Color(0xFFF4F4F4),
    surfaceVariant = Color(0xFF303030),
    onSurfaceVariant = Color(0xFFC6C6C6),
    surfaceContainerLow = Color(0xFF202020),
    surfaceContainer = Color(0xFF252525),
    surfaceContainerHigh = Color(0xFF2D2D2D),
    outline = Color(0xFF919191),
    outlineVariant = Color(0xFF494949),
    error = Color(0xFFF4F4F4),
    onError = Color(0xFF202020),
    errorContainer = Color(0xFF383838),
    onErrorContainer = Color(0xFFF4F4F4),
)
