package space.dector.pwk.net

import kotlinx.serialization.Serializable

data class Huddle(
    val uid: String,
    val title: String,
    val cwd: String,
    val projectId: String?,
    val projectName: String?,
    val createdAt: String,
    val archived: Boolean,
    val completed: Boolean,
    val hasDraft: Boolean,
)

enum class HuddleStatus(val label: String) {
    Running("Running"),
    Blocked("Blocked"),
    ReadyToCheck("Ready to check"),
}

@Serializable
data class DraftVersion(val text: String, val revision: Long)

data class DraftWrite(val version: DraftVersion, val conflict: Boolean)

data class Notice(val id: String, val huddleUid: String, val title: String, val type: String)

enum class Tone(val label: String, internal val wireName: String) {
    RAW("RAW", "raw"),
    ITERATE("ITERATE", "iterate"),
    TELL("TELL", "tell"),
    ASKME("ASKME", "askme"),
    ASKME_MK2("ASKME-mk2", "askme-mk2"),
}

data class ChatMessage(
    val id: String,
    val role: String,
    val content: String,
    val thinking: String,
    val toolCalls: List<ChatToolCall>,
    val timestamp: Long = 0,
)

data class ChatToolCall(val name: String, val status: String, val command: String?)

@Serializable
data class ContextUsage(val tokens: Long, val contextWindow: Long)

@Serializable
data class SessionUsage(val input: Long, val output: Long, val cacheRead: Long? = null)

data class ChatConfig(val project: String = "", val model: String = "", val reasoning: String = "")

data class ChatState(
    val messages: List<ChatMessage>,
    val tone: Tone,
    val status: String,
    val error: String,
    val finishedReplyId: Long,
    val contextUsage: ContextUsage? = null,
    val sessionUsage: SessionUsage? = null,
    val quotaUsedPercent: Double? = null,
    val activeModel: String? = null,
)

sealed interface ChatEvent {
    data class State(val state: ChatState) : ChatEvent
    data class Metadata(val title: String, val archived: Boolean, val config: ChatConfig?) : ChatEvent
    data class Activity(val activity: String) : ChatEvent
    data class Ack(val requestId: String) : ChatEvent
    data class Error(val requestId: String, val message: String) : ChatEvent
}
