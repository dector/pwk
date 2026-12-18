package space.dector.pwk

import android.content.SharedPreferences
import android.os.SystemClock
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import org.json.JSONObject
import space.dector.pwk.net.DraftVersion
import space.dector.pwk.net.PwkApi

internal fun huddleStorageKey(server: String, uid: String): String = "${server.length}:$server$uid"

/** Main-thread draft state. An in-flight operation retains ownership even if the huddle closes. */
internal class DraftSync(
    private val api: PwkApi,
    private val uid: String,
    private val prefs: SharedPreferences,
    private val scope: CoroutineScope,
    private val changed: () -> Unit,
) {
    private val storageKey = huddleStorageKey(api.baseUrl, uid)
    private val stored = prefs.getString(storageKey, null)?.let { JSONObject(it) }
    var text = stored?.getString("text").orEmpty()
        private set
    private var base = stored?.takeUnless { it.isNull("base") }?.getLong("base")
    var conflict = stored?.optJSONObject("conflict")?.let {
        DraftVersion(text = it.getString("text"), revision = it.getLong("revision"))
    }
        private set
    private var dirty = stored != null
    private var editVersion = 0L
    private var resolution = 0L
    private var held = false
    private var active = false
    private var writable = false
    private var flushPending = false
    private var inFlight = false
    private var timer: Job? = null
    private var readAt = 0L
    private var writeAt = 0L
    private var retryAt = 0L
    private var syncError: String? = null
    private var storageError = false

    val canHold: Boolean
        get() = active && writable && base != null && conflict == null && !inFlight && !held

    val status: String?
        get() = when {
            storageError -> "Could not save draft on this device"
            conflict != null -> "Draft changed on the server"
            syncError != null -> if (active) "$syncError. Retrying…" else syncError
            inFlight -> "Syncing draft…"
            dirty -> "Draft saved on this device"
            base == null && active -> "Loading draft…"
            else -> null
        }

    fun setActive(active: Boolean, writable: Boolean, flushOnDetach: Boolean = false) {
        val flush = !active && flushOnDetach && this.writable && dirty && conflict == null
        if (this.active == active && this.writable == writable && flushPending == flush) return
        if (active && !this.active) {
            readAt = 0
            retryAt = 0
        }
        this.active = active
        this.writable = writable
        flushPending = flush
        schedule()
    }

    fun refresh() {
        readAt = 0
        retryAt = 0
        schedule()
    }

    fun edit(value: String) {
        if (value == text) return
        updateText(value)
        writeAt = now() + DEBOUNCE_MS
        finishChange()
    }

    fun resolve(keepLocal: Boolean) {
        val remote = conflict ?: return
        resolution++ // Do not reapply a GET started before this choice.
        editVersion++
        base = remote.revision
        conflict = null
        if (!keepLocal) text = remote.text
        dirty = keepLocal && text != remote.text
        writeAt = 0
        retryAt = 0
        syncError = null
        finishChange()
    }

    fun holdForSend(): Long? {
        if (!canHold) return null
        held = true
        schedule()
        return editVersion
    }

    fun finishSend(acceptedVersion: Long? = null, allowClear: Boolean = true) {
        held = false
        if (allowClear && acceptedVersion == editVersion && conflict == null) {
            // No draft I/O runs during the send. Keep its exact base revision for the clear CAS.
            updateText("")
            writeAt = 0
            finishChange()
        } else {
            schedule()
            changed()
        }
    }

    private fun updateText(value: String) {
        text = value
        editVersion++
        dirty = true
    }

    private fun finishChange() {
        val editor = prefs.edit()
        if (dirty) {
            val record = JSONObject().put("text", text).put("base", base ?: JSONObject.NULL)
            conflict?.let {
                record.put("conflict", JSONObject().put("text", it.text).put("revision", it.revision))
            }
            editor.putString(storageKey, record.toString())
        } else {
            editor.remove(storageKey)
        }
        // Commit before returning the edit so leaving the screen/process cannot drop it.
        storageError = !editor.commit()
        schedule()
        changed()
    }

    private fun schedule() {
        timer?.cancel()
        timer = null
        if (!dirty || conflict != null) flushPending = false
        if (inFlight || held || (!active && !flushPending)) return
        val canWrite = dirty && writable && base != null && conflict == null
        val due = if (canWrite) minOf(readAt, writeAt) else readAt
        val wait = if (flushPending) 0L else (maxOf(due, retryAt) - now()).coerceAtLeast(0)
        timer = scope.launch {
            // Yield even for an immediate pulse so the timer handle is set before clearing it.
            delay(wait.coerceAtLeast(1))
            timer = null
            sync()
        }
    }

    private suspend fun sync() {
        inFlight = true
        try {
            changed()
            if (!active && !flushPending) return
            val revision = base
            // A detached draft only reads to establish a safe CAS base, then gets one write attempt.
            if (revision == null || (active && now() >= readAt)) {
                val choice = resolution
                val remote = api.getDraft(uid)
                if (choice == resolution) reconcileRead(remote)
                readAt = now() + READ_INTERVAL_MS
            } else {
                if (!dirty || conflict != null || (!writable && !flushPending)) return
                flushPending = false
                val version = editVersion
                val result = api.putDraft(uid, revision, text)
                if (result.conflict) {
                    if (result.version.text == text) adopt(result.version)
                    else conflict = result.version
                } else {
                    base = result.version.revision
                    // An edit during this write is still based on our own successful CAS.
                    if (version == editVersion || text == result.version.text) adopt(result.version)
                }
            }
            syncError = null
            retryAt = 0
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
            flushPending = false
            syncError = "Draft sync unavailable"
            retryAt = now() + RETRY_MS
        } finally {
            inFlight = false
            finishChange()
        }
    }

    private fun reconcileRead(remote: DraftVersion) {
        when {
            conflict != null -> conflict = remote
            !dirty || text == remote.text -> adopt(remote)
            base == null && remote.revision == 0L && remote.text.isEmpty() -> base = remote.revision
            base != remote.revision -> conflict = remote
        }
    }

    private fun adopt(remote: DraftVersion) {
        text = remote.text
        base = remote.revision
        dirty = false
        conflict = null
    }

    private fun now(): Long = SystemClock.elapsedRealtime()

    private companion object {
        const val DEBOUNCE_MS = 450L
        const val READ_INTERVAL_MS = 8_000L
        const val RETRY_MS = 5_000L
    }
}
