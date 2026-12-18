package space.dector.pwk

import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.SystemBarStyle
import androidx.activity.compose.BackHandler
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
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
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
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
    LifecycleStartEffect(model) {
        model.setForeground(true)
        onStopOrDispose { model.setForeground(false) }
    }

    var settings by rememberSaveable { mutableStateOf(false) }
    var archive by rememberSaveable { mutableStateOf(ArchiveFilter.Open) }
    var workdir by rememberSaveable { mutableStateOf<String?>(null) }
    var project by rememberSaveable { mutableStateOf<String?>(null) }
    val chat = state.chat
    val history = key(chat?.uid) { rememberLazyListState() }

    BackHandler(enabled = settings || chat != null) {
        if (settings) settings = false else model.closeHuddle()
    }

    Surface(Modifier.fillMaxSize(), color = MaterialTheme.colorScheme.background) {
        Column(Modifier.fillMaxSize().safeDrawingPadding().imePadding()) {
            if (settings) {
                ServerSettings(state.serverUrl, state.serverError, model::saveServer) { settings = false }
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
                    HuddleScreen(
                        state = state,
                        archive = archive,
                        workdir = workdir,
                        project = project,
                        onArchive = { archive = it },
                        onWorkdir = { workdir = it },
                        onProject = { project = it },
                        onOpen = model::openHuddle,
                        onRefresh = model::refresh,
                        onSettings = { settings = true },
                    )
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
