package space.dector.pwk.net

import java.io.IOException
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.decodeFromJsonElement

internal val wireJson = Json { ignoreUnknownKeys = true }

internal fun JsonObject.eventType(): String = (get("type") as? JsonPrimitive)
    ?.takeIf { it.isString }?.content ?: throw IOException("PWK event is missing its type")

@Serializable
internal data class HuddleListFrame(val items: List<HuddleListItem>)

@Serializable
internal data class HuddleListItem(
    val uid: String,
    val title: String,
    val location: Location,
    val project: Project? = null,
    @SerialName("created_at") val createdAt: String,
    val archived: Boolean,
    val completed: Boolean,
    @SerialName("has_draft") val hasDraft: Boolean,
) {
    fun toModel() = Huddle(uid, title, location.cwd, project?.id, project?.name, createdAt, archived, completed, hasDraft)

    @Serializable
    data class Location(val cwd: String)

    @Serializable
    data class Project(val id: String, val name: String)
}

@Serializable
internal data class HuddleActivityFrame(
    val working: List<String>,
    val failed: List<String>,
    @SerialName("needs_attention") val needsAttention: List<String>,
) {
    fun statuses(): Map<String, HuddleStatus> = buildMap {
        for (uid in needsAttention) put(uid, HuddleStatus.ReadyToCheck)
        for (uid in failed) put(uid, HuddleStatus.Blocked)
        for (uid in working) put(uid, HuddleStatus.Running)
    }
}

@Serializable
internal data class CreateHuddleFrame(val cwd: String)

@Serializable
internal data class CreatedHuddleFrame(val uid: String, val title: String)

@Serializable
internal data class DraftPutFrame(@SerialName("base_revision") val baseRevision: Long, val text: String)

@Serializable
internal data class NoticeFrame(val id: String, @SerialName("huddle_uid") val huddleUid: String, val title: String)

internal fun decodeChatEvent(type: String, frame: JsonObject): ChatEvent? = when (type) {
    "snapshot", "update" -> ChatEvent.State(wireJson.decodeFromJsonElement<StateFrame>(frame).state.toModel())
    "huddle" -> wireJson.decodeFromJsonElement<MetadataFrame>(frame).huddle.let {
        ChatEvent.Metadata(it.title, it.archived, it.config?.toModel())
    }
    "activity" -> ChatEvent.Activity(wireJson.decodeFromJsonElement<ActivityFrame>(frame).activity)
    "ack" -> ChatEvent.Ack(wireJson.decodeFromJsonElement<AckFrame>(frame).requestId)
    "error" -> wireJson.decodeFromJsonElement<ErrorFrame>(frame).let { ChatEvent.Error(it.requestId, it.message) }
    else -> null
}

@Serializable
private data class StateFrame(val state: State)

@Serializable
private data class State(
    val messages: List<Message>,
    val tone: String = "", // Absent in read-only snapshots and on engines without tone support.
    val status: String,
    val error: String = "",
    val finishedReplyId: Long = 0,
    val contextUsage: ContextUsage? = null,
    val sessionUsage: SessionUsage? = null,
    val rateLimits: RateLimits? = null,
    val thinkingLevels: ThinkingLevels? = null,
) {
    fun toModel() = ChatState(
        messages.map { message ->
            ChatMessage(message.id, message.role, message.content, message.thinking,
                message.toolCalls.map(ToolCall::toModel), message.timestamp)
        },
        Tone.entries.firstOrNull { it.wireName == tone } ?: Tone.RAW,
        status,
        error,
        finishedReplyId,
        contextUsage,
        sessionUsage,
        rateLimits?.windows?.filter { it.windowMinutes > 0 }?.minByOrNull { it.windowMinutes }?.usedPercent,
        thinkingLevels?.model?.takeIf { it.isNotBlank() },
    )
}

@Serializable
private data class Message(
    val id: String,
    val role: String,
    val content: String,
    val thinking: String = "",
    val toolCalls: List<ToolCall> = emptyList(),
    val timestamp: Long = 0,
)

@Serializable
private data class ToolCall(
    val name: String,
    val status: String = "",
    val arguments: JsonElement? = null,
) {
    fun toModel() = ChatToolCall(name, status, ((arguments as? JsonObject)?.get("command") as? JsonPrimitive)
        ?.takeIf { it.isString }?.contentOrNull)
}

@Serializable
private data class RateLimits(val windows: List<RateLimitWindow> = emptyList())

@Serializable
private data class RateLimitWindow(val windowMinutes: Int, val usedPercent: Double)

@Serializable
private data class ThinkingLevels(val model: String = "")

@Serializable
private data class MetadataFrame(val huddle: Metadata) {
    @Serializable
    data class Metadata(val title: String, val archived: Boolean, val config: Config? = null)

    @Serializable
    data class Config(
        @SerialName("project_name") val projectName: String = "",
        val model: String = "",
        @SerialName("thinking_level") val thinkingLevel: String = "",
    ) {
        fun toModel() = ChatConfig(projectName, model, thinkingLevel)
    }
}

@Serializable
private data class ActivityFrame(val activity: String)

@Serializable
private data class AckFrame(val requestId: String)

@Serializable
private data class ErrorFrame(val requestId: String = "", val message: String)
