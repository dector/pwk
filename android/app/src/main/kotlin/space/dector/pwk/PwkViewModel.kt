package space.dector.pwk

import android.app.Application
import android.content.Context
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import java.util.UUID
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Job
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.collect
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import space.dector.pwk.net.ChatConfig
import space.dector.pwk.net.ChatConnection
import space.dector.pwk.net.ChatEvent
import space.dector.pwk.net.ChatMessage
import space.dector.pwk.net.ChatState
import space.dector.pwk.net.ContextUsage
import space.dector.pwk.net.SessionUsage
import space.dector.pwk.net.DraftVersion
import space.dector.pwk.net.Huddle
import space.dector.pwk.net.HuddleStatus
import space.dector.pwk.net.Notice
import space.dector.pwk.net.PwkApi
import space.dector.pwk.net.Tone

data class PwkUiState(
    val serverUrl: String = "",
    val serverError: String? = null,
    val items: List<Huddle> = emptyList(),
    val huddleStatuses: Map<String, HuddleStatus> = emptyMap(),
    val listLoading: Boolean = false,
    val listError: String? = null,
    val archivingUids: Set<String> = emptySet(),
    val archiveError: String? = null,
    val showCreate: Boolean = false,
    val creating: Boolean = false,
    val createError: String? = null,
    val chat: ChatUiState? = null,
    val notices: List<Notice> = emptyList(),
)

data class ChatUiState(
    val uid: String,
    val title: String,
    val archived: Boolean,
    val connected: Boolean,
    val messages: List<ChatMessage>,
    val status: String,
    val error: String?,
    val draft: String,
    val draftStatus: String?,
    val draftConflict: DraftVersion?,
    val tone: Tone,
    val sending: Boolean,
    val canSend: Boolean,
    val config: ChatConfig? = null,
    val contextUsage: ContextUsage? = null,
    val sessionUsage: SessionUsage? = null,
    val quotaUsedPercent: Double? = null,
    val activeModel: String? = null,
    val readOnly: Boolean = archived,
)

/** Owns UI state and foreground connections. All state changes run on the main thread. */
class PwkViewModel(application: Application) : AndroidViewModel(application) {
    private val prefs = application.getSharedPreferences("pwk_sessions", Context.MODE_PRIVATE)
    private val draftPrefs = application.getSharedPreferences("pwk_drafts", Context.MODE_PRIVATE)
    private val savedServer = prefs.getString(SERVER_KEY, "").orEmpty()
    private var api = try {
        savedServer.takeIf { it.isNotBlank() }?.let(::PwkApi)
    } catch (_: IllegalArgumentException) {
        null
    }
    private val ui = MutableStateFlow(PwkUiState(
        serverUrl = api?.baseUrl ?: savedServer,
        serverError = if (api == null && savedServer.isNotBlank()) "Invalid saved server URL" else null,
    ))
    val state: StateFlow<PwkUiState> = ui.asStateFlow()

    private var foreground = false
    private var chat: Session? = null
    private var chatJob: Job? = null
    private var noticeJob: Job? = null
    private var statusJob: Job? = null
    private var listJob: Job? = null
    private var listEpoch = 0L
    private var listAgain = false
    private var recentCounter = prefs.getLong(RECENT_COUNTER, 0)
    private val drafts = mutableMapOf<String, DraftSync>()
    private val uncertainSends = mutableSetOf<String>()
    private val inboxes = mutableMapOf<String, Inbox>()

    fun setForeground(active: Boolean) {
        if (foreground == active) return
        foreground = active
        if (active) {
            refresh()
            startNotifications()
            startHuddleStatuses()
            chat?.let {
                updateDraftAccess(it)
                startChat(it)
            }
        } else {
            stopList()
            stopNotifications()
            stopHuddleStatuses()
            stopChat()
        }
        publishChat()
    }

    fun saveServer(url: String) {
        val next = try {
            PwkApi(url.trim())
        } catch (e: IllegalArgumentException) {
            ui.value = ui.value.copy(serverError = e.message ?: "Invalid server URL")
            return
        }
        if (!prefs.edit().putString(SERVER_KEY, next.baseUrl).commit()) {
            ui.value = ui.value.copy(serverError = "Could not save server URL")
            return
        }
        if (api?.baseUrl == next.baseUrl) {
            ui.value = ui.value.copy(serverError = null)
            if (foreground) refresh()
            return
        }
        stopChat()
        chat = null
        stopList()
        stopNotifications()
        stopHuddleStatuses()
        api = next
        ui.value = PwkUiState(serverUrl = next.baseUrl, notices = inboxes[next.baseUrl]?.notices.orEmpty())
        if (foreground) {
            refresh()
            startNotifications()
            startHuddleStatuses()
        }
    }

    fun refresh() {
        refreshList()
        chat?.draft?.refresh()
    }

    fun showCreateHuddle(show: Boolean) {
        if (api == null || ui.value.creating) return
        ui.value = ui.value.copy(showCreate = show, createError = null)
    }

    fun createHuddle(cwd: String) {
        val server = api ?: return
        if (!ui.value.showCreate || ui.value.creating || cwd.isBlank()) return
        ui.value = ui.value.copy(creating = true, createError = null)
        viewModelScope.launch {
            try {
                val created = server.createHuddle(cwd)
                if (api !== server) return@launch
                ui.value = ui.value.copy(showCreate = false)
                openHuddle(created.uid, created.title)
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                if (api === server) {
                    ui.value = ui.value.copy(createError = "Could not confirm creation: ${e.message ?: "Unknown error"}")
                }
            } finally {
                if (api === server) {
                    ui.value = ui.value.copy(creating = false)
                    if (foreground) refreshList()
                }
            }
        }
    }

    fun archiveHuddle(uid: String) {
        val server = api ?: return
        val state = ui.value
        if (uid in state.archivingUids || state.items.none { it.uid == uid && !it.archived }) return
        ui.value = state.copy(archivingUids = state.archivingUids + uid, archiveError = null)
        viewModelScope.launch {
            try {
                server.archiveHuddle(uid)
                if (api !== server) return@launch
                // A list request started before the archive may still return the old row.
                stopList()
                ui.value = ui.value.copy(items = ui.value.items.map {
                    if (it.uid == uid) it.copy(archived = true) else it
                })
                val session = chat?.takeIf { it.uid == uid }
                if (session != null) {
                    session.archived = true
                    updateDraftAccess(session)
                    publishChat()
                } else {
                    drafts[huddleStorageKey(server.baseUrl, uid)]?.setActive(false, false)
                }
                if (foreground) refreshList()
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                if (api === server) {
                    ui.value = ui.value.copy(archiveError = "Could not archive huddle: ${e.message ?: "Unknown error"}")
                }
            } finally {
                if (api === server) ui.value = ui.value.copy(archivingUids = ui.value.archivingUids - uid)
            }
        }
    }

    fun openHuddle(uid: String) = openHuddle(uid, createdTitle = null)

    private fun openHuddle(uid: String, createdTitle: String?) {
        val server = api ?: return
        if (uid.isBlank() || chat?.uid == uid) return
        stopChat(flushDraft = foreground)
        val item = ui.value.items.firstOrNull { it.uid == uid }
        val notice = ui.value.notices.firstOrNull { it.huddleUid == uid }
        val key = huddleStorageKey(server.baseUrl, uid)
        val draft = drafts.getOrPut(key) { DraftSync(server, uid, draftPrefs, viewModelScope, ::publishChat) }
        val session = Session(server, uid, key, item?.title ?: createdTitle ?: notice?.title ?: uid, item?.archived ?: false, draft)
        chat = session
        recordRecent(server.baseUrl, uid)
        if (foreground) {
            updateDraftAccess(session)
            startChat(session)
        }
        publishChat()
    }

    fun closeHuddle() {
        stopChat(flushDraft = foreground)
        chat = null
        publishChat()
        if (foreground) refreshList()
    }

    fun editDraft(text: String) {
        chat?.takeIf { !it.readOnly }?.draft?.edit(text)
    }

    fun resolveDraft(keepLocal: Boolean) {
        chat?.takeIf { !it.readOnly }?.draft?.resolve(keepLocal)
    }

    fun chooseTone(tone: Tone) {
        val session = chat?.takeIf { !it.readOnly } ?: return
        session.chosenTone = tone
        publishChat()
    }

    fun sendPrompt() {
        val session = chat ?: return
        if (!canSend(session)) return
        val connection = session.connection ?: return
        val prompt = session.draft.text.trim()
        val version = session.draft.holdForSend() ?: return
        val pending = Pending(UUID.randomUUID().toString(), version, session.snapshotNumber)
        session.pending = pending
        session.commandError = null
        uncertainSends.remove(session.key)
        if (connection.submit(pending.id, prompt, session.tone)) {
            session.replyTimer = viewModelScope.launch {
                delay(ACK_TIMEOUT_MS)
                if (chat === session && session.pending === pending) abandonSend(session)
            }
        } else {
            session.pending = null
            session.commandError = "Prompt was not queued. Draft kept."
            session.draft.finishSend()
        }
        publishChat()
    }

    fun dismissNotice(id: String) {
        val server = api ?: return
        val inbox = inboxes[server.baseUrl] ?: return
        inbox.notices = inbox.notices.filterNot { it.id == id }
        ui.value = ui.value.copy(notices = inbox.notices)
    }

    private fun refreshList() {
        val server = api ?: return
        if (listJob?.isActive == true) {
            listAgain = true
            return
        }
        val epoch = ++listEpoch
        ui.value = ui.value.copy(listLoading = true, listError = null)
        listJob = viewModelScope.launch {
            do {
                listAgain = false
                try {
                    val items = server.listHuddles()
                    if (listEpoch != epoch) return@launch
                    ui.value = ui.value.copy(items = ordered(server.baseUrl, items), listError = null)
                    for (item in items) {
                        if (item.archived && item.uid != chat?.uid) {
                            drafts[huddleStorageKey(server.baseUrl, item.uid)]?.setActive(false, false)
                        }
                    }
                    chat?.takeIf { !it.hasMetadata }?.let { session ->
                        items.firstOrNull { it.uid == session.uid }?.let {
                            session.title = it.title
                            session.archived = it.archived
                            updateDraftAccess(session)
                            publishChat()
                        }
                    }
                } catch (e: CancellationException) {
                    throw e
                } catch (e: Exception) {
                    if (listEpoch != epoch) return@launch
                    ui.value = ui.value.copy(listError = e.message ?: "Could not load huddles")
                }
            } while (listAgain && currentCoroutineContext().isActive)
            if (listEpoch == epoch) ui.value = ui.value.copy(listLoading = false)
        }
    }

    private fun stopList() {
        listEpoch++
        listAgain = false
        listJob?.cancel()
        listJob = null
        ui.value = ui.value.copy(listLoading = false)
    }

    // The server emits UTC RFC 3339. Dropping Z sorts the optional fractional seconds correctly.
    private fun ordered(server: String, items: List<Huddle>): List<Huddle> =
        items.sortedWith(compareByDescending<Huddle> {
            prefs.getLong(recentKey(server, it.uid), 0)
        }.thenByDescending { it.createdAt.removeSuffix("Z") }.thenBy { it.uid })

    private fun recordRecent(server: String, uid: String) {
        prefs.edit().putLong(recentKey(server, uid), ++recentCounter).putLong(RECENT_COUNTER, recentCounter).apply()
        if (api?.baseUrl == server) ui.value = ui.value.copy(items = ordered(server, ui.value.items))
    }

    private fun recentKey(server: String, uid: String) = "recent:${huddleStorageKey(server, uid)}"

    private fun startHuddleStatuses() {
        val server = api ?: return
        statusJob = viewModelScope.launch {
            var retry = RETRY_START_MS
            while (currentCoroutineContext().isActive && foreground && api === server) {
                try {
                    server.huddleStatuses().collect { statuses ->
                        if (!foreground || api !== server) return@collect
                        retry = RETRY_START_MS
                        ui.value = ui.value.copy(huddleStatuses = statuses)
                    }
                } catch (e: CancellationException) {
                    throw e
                } catch (_: Exception) {
                    // Don’t keep showing stale activity while reconnecting.
                }
                if (foreground && api === server) ui.value = ui.value.copy(huddleStatuses = emptyMap())
                delay(retry)
                retry = nextRetry(retry)
            }
        }
    }

    private fun stopHuddleStatuses() {
        statusJob?.cancel()
        statusJob = null
        ui.value = ui.value.copy(huddleStatuses = emptyMap())
    }

    private fun startNotifications() {
        val server = api ?: return
        noticeJob = viewModelScope.launch {
            var retry = RETRY_START_MS
            while (currentCoroutineContext().isActive && foreground && api === server) {
                try {
                    server.notifications().collect { notice ->
                        if (!foreground || api !== server) return@collect
                        retry = RETRY_START_MS
                        val inbox = inboxes.getOrPut(server.baseUrl) { Inbox() }
                        if (inbox.seen.add(notice.id)) {
                            inbox.notices = listOf(notice) + inbox.notices
                            ui.value = ui.value.copy(notices = inbox.notices)
                            recordRecent(server.baseUrl, notice.huddleUid)
                            refreshList()
                        }
                    }
                } catch (e: CancellationException) {
                    throw e
                } catch (_: Exception) {
                    // Live feed only; there is no offline replay to request on reconnect.
                }
                delay(retry)
                retry = nextRetry(retry)
            }
        }
    }

    private fun stopNotifications() {
        noticeJob?.cancel()
        noticeJob = null
    }

    private fun startChat(session: Session) {
        chatJob = viewModelScope.launch {
            var retry = RETRY_START_MS
            while (currentCoroutineContext().isActive && foreground && chat === session) {
                var connection: ChatConnection? = null
                var disconnectError: String? = null
                try {
                    val attempt = session.api.chat(session.uid)
                    connection = attempt
                    session.connection = attempt
                    session.activity = "idle"
                    session.markedReply = 0
                    session.hasMetadata = false
                    attempt.events.collect { event ->
                        if (!foreground || chat !== session || session.connection !== attempt) return@collect
                        onChatEvent(session, attempt, event)
                        if (event is ChatEvent.State) retry = RETRY_START_MS
                    }
                } catch (e: CancellationException) {
                    throw e
                } catch (e: Exception) {
                    disconnectError = e.message
                } finally {
                    if (foreground && chat === session && session.connection === connection) {
                        session.connection = null
                        session.ready = false
                        session.hasMetadata = false
                        session.connectionError = disconnectError ?: session.connectionError ?: "Chat disconnected. Reconnecting…"
                        updateDraftAccess(session)
                        abandonSend(session)
                        clearSettling(session)
                        publishChat()
                    }
                }
                delay(retry)
                retry = nextRetry(retry)
            }
        }
    }

    private fun stopChat(flushDraft: Boolean = false) {
        // Backgrounding or changing servers also revokes flushes for already closed huddles.
        if (!flushDraft) drafts.values.forEach { it.setActive(false, false) }
        chat?.let { session ->
            session.connection = null
            session.ready = false
            session.hasMetadata = false
            session.connectionError = null
            if (flushDraft) session.draft.setActive(false, false, flushOnDetach = true)
            abandonSend(session)
            clearSettling(session)
        }
        chatJob?.cancel()
        chatJob = null
    }

    private fun onChatEvent(session: Session, connection: ChatConnection, event: ChatEvent) {
        when (event) {
            is ChatEvent.State -> {
                val previous = session.snapshot
                val next = event.state
                session.snapshot = next
                session.snapshotNumber++
                session.ready = true
                session.connectionError = null
                clearSettling(session)
                updateDraftAccess(session)
                if (previous != null && (next.finishedReplyId > previous.finishedReplyId ||
                        (next.status == "failed" && previous.status != "failed"))) {
                    recordRecent(session.api.baseUrl, session.uid)
                    refreshList()
                }
                publishChat()
                val reply = next.finishedReplyId
                if (next.status != "read_only" && reply > session.markedReply && foreground && chat === session &&
                    session.connection === connection && connection.markReplySeen(reply)) {
                    session.markedReply = reply
                }
            }
            is ChatEvent.Metadata -> {
                session.hasMetadata = true
                session.title = event.title
                session.archived = event.archived
                session.config = event.config
                updateDraftAccess(session)
            }
            is ChatEvent.Activity -> session.activity = event.activity
            is ChatEvent.Ack -> {
                val pending = session.pending
                if (pending != null && event.requestId == pending.id) {
                    clearPending(session)
                    if (session.snapshotNumber == pending.snapshotNumber) waitForRunState(session)
                    session.draft.finishSend(pending.draftVersion, allowClear = !session.readOnly)
                    recordRecent(session.api.baseUrl, session.uid)
                    refreshList()
                }
            }
            is ChatEvent.Error -> {
                if (session.pending?.id == event.requestId) {
                    clearPending(session)
                    session.commandError = event.message
                    session.draft.finishSend()
                } else if (event.requestId.isNullOrEmpty()) {
                    session.connectionError = event.message
                }
            }
        }
        publishChat()
    }

    private fun clearPending(session: Session) {
        session.pending = null
        session.replyTimer?.cancel()
        session.replyTimer = null
    }

    private fun abandonSend(session: Session) {
        if (session.pending == null) return
        clearPending(session)
        // A successful socket enqueue is not proof of acceptance. Never replay it on reconnect.
        uncertainSends.add(session.key)
        session.draft.finishSend()
    }

    private fun waitForRunState(session: Session) {
        session.settling = viewModelScope.launch {
            delay(SETTLE_MS)
            session.settling = null
            if (chat === session) publishChat()
        }
    }

    private fun clearSettling(session: Session) {
        session.settling?.cancel()
        session.settling = null
    }

    private fun updateDraftAccess(session: Session) {
        // Require both archive metadata and chat state before writing, even when opened from a notice.
        session.draft.setActive(foreground, session.hasMetadata && session.ready && !session.readOnly)
    }

    private fun canSend(session: Session): Boolean = foreground && session.ready && !session.readOnly &&
        session.connection != null && session.pending == null && session.settling == null &&
        session.activity != "preparing" && session.snapshot?.status.orEmpty() in SENDABLE_STATUSES &&
        session.draft.text.isNotBlank() && session.draft.canHold

    private fun publishChat() {
        ui.value = ui.value.copy(chat = chat?.let { session ->
            val snapshot = session.snapshot
            ChatUiState(
                uid = session.uid,
                title = session.title,
                archived = session.archived,
                connected = foreground && session.ready,
                messages = snapshot?.messages.orEmpty(),
                status = when {
                    !foreground -> "offline"
                    session.activity == "preparing" -> "preparing"
                    !session.ready -> "connecting"
                    session.settling != null -> "preparing"
                    else -> snapshot?.status ?: "connecting"
                },
                error = if (session.key in uncertainSends) {
                    "Delivery wasn't confirmed. Draft kept. Check the conversation before sending again."
                } else {
                    session.commandError ?: session.connectionError ?: snapshot?.error?.takeIf { it.isNotBlank() }
                },
                draft = session.draft.text,
                draftStatus = session.draft.status,
                draftConflict = session.draft.conflict,
                tone = session.tone,
                sending = session.pending != null,
                canSend = canSend(session),
                config = session.config,
                contextUsage = snapshot?.contextUsage,
                sessionUsage = snapshot?.sessionUsage,
                quotaUsedPercent = snapshot?.quotaUsedPercent,
                activeModel = snapshot?.activeModel,
                readOnly = session.readOnly,
            )
        })
    }

    private class Inbox {
        val seen = mutableSetOf<String>()
        var notices = emptyList<Notice>()
    }

    private class Session(
        val api: PwkApi,
        val uid: String,
        val key: String,
        var title: String,
        var archived: Boolean,
        val draft: DraftSync,
    ) {
        var hasMetadata = false
        var connection: ChatConnection? = null
        var ready = false
        var snapshot: ChatState? = null
        var config: ChatConfig? = null
        var snapshotNumber = 0L
        var activity = "idle"
        var chosenTone: Tone? = null
        var connectionError: String? = null
        var commandError: String? = null
        var markedReply = 0L
        var pending: Pending? = null
        var replyTimer: Job? = null
        var settling: Job? = null
        val tone: Tone get() = chosenTone ?: snapshot?.tone ?: Tone.RAW
        val readOnly: Boolean get() = archived || snapshot?.status == "read_only"
    }

    private data class Pending(val id: String, val draftVersion: Long, val snapshotNumber: Long)

    private companion object {
        const val SERVER_KEY = "server_url"
        const val RECENT_COUNTER = "recent_counter"
        const val RETRY_START_MS = 500L
        const val ACK_TIMEOUT_MS = 70_000L
        const val SETTLE_MS = 3_000L
        val SENDABLE_STATUSES = setOf("created", "idle", "failed")
        fun nextRetry(current: Long) = (current * 2).coerceAtMost(8_000L)
    }
}
