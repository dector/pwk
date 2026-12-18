package space.dector.pwk.net

import java.io.IOException
import java.util.concurrent.atomic.AtomicBoolean
import kotlinx.coroutines.channels.awaitClose
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.buffer
import kotlinx.coroutines.flow.callbackFlow
import kotlinx.coroutines.flow.emitAll
import kotlinx.coroutines.flow.flow
import kotlinx.coroutines.isActive
import kotlinx.serialization.SerializationException
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import okio.ByteString

class ChatConnection internal constructor(client: OkHttpClient, request: Request) {
    private val collected = AtomicBoolean()
    private val commands = SocketCommands()

    /** Collect once. Cancel collection to disconnect; call [PwkApi.chat] for a new connection. */
    val events: Flow<ChatEvent> = flow {
        check(collected.compareAndSet(false, true)) { "ChatConnection events can only be collected once" }
        emitAll(socketEvents(client, request, commands, ::decodeChatReadiness) { frame ->
            decodeChatEvent(frame.eventType(), frame)
        })
    }

    /** True means queued on the socket, not accepted by the server. Wait for Ack or Error. */
    fun submit(requestId: String, text: String, tone: Tone): Boolean = commands.send(buildJsonObject {
        put("type", "submit")
        put("requestId", requestId)
        put("content", text)
        put("tone", tone.wireName)
    })

    // No request ID is needed: the server only sends an ack for this command if one was supplied.
    fun markReplySeen(replyId: Long): Boolean {
        if (replyId <= 0 || replyId >= (1L shl 53)) return false
        return commands.send(buildJsonObject {
            put("type", "mark_reply_seen")
            put("replyId", replyId)
        })
    }
}

private fun decodeChatReadiness(frame: JsonObject, event: ChatEvent): Boolean? =
    if (event is ChatEvent.State && frame.eventType() == "snapshot") event.state.status != "read_only" else null

internal class SocketCommands {
    private var boundSend: ((String) -> Boolean)? = null
    private var stopped = false

    @Synchronized
    fun bind(send: ((String) -> Boolean)?) {
        if (!stopped) boundSend = send
    }

    @Synchronized
    fun stop() {
        stopped = true
        boundSend = null
    }

    @Synchronized
    fun send(frame: JsonObject): Boolean {
        val send = boundSend ?: return false
        val text = frame.toString()
        // The server caps incoming chat commands at 64 KiB, including JSON overhead.
        if (text.encodeToByteArray().size > 64 * 1024) return false
        return send(text)
    }
}

internal fun <T : Any> socketEvents(
    client: OkHttpClient,
    request: Request,
    commands: SocketCommands? = null,
    readiness: (JsonObject, T) -> Boolean? = { _, _ -> null },
    decode: (JsonObject) -> T?,
): Flow<T> = callbackFlow {
    fun fail(socket: WebSocket, error: Throwable) {
        commands?.stop()
        // Close rather than cancel the channel: already queued events drain before the error.
        close(error)
        socket.cancel()
    }

    val socket = client.newWebSocket(request, object : WebSocketListener() {
        override fun onOpen(webSocket: WebSocket, response: Response) {
            try {
                checkVersion(response)
            } catch (e: IOException) {
                fail(webSocket, e)
            }
        }

        override fun onMessage(webSocket: WebSocket, text: String) {
            if (!isActive) return
            try {
                val frame = wireJson.decodeFromString<JsonObject>(text)
                val event = decode(frame) ?: return
                when (readiness(frame, event)) {
                    true -> commands?.bind { message ->
                        if (!isActive) false
                        else if (webSocket.send(message)) true
                        else {
                            fail(webSocket, IOException("PWK WebSocket rejected a command"))
                            false
                        }
                    }
                    false -> commands?.bind(null)
                    null -> Unit
                }
                // OkHttp calls onMessage sequentially. Never launch one coroutine per frame,
                // conflate frames, or silently continue after a full queue.
                if (trySend(event).isFailure) fail(webSocket, IOException("PWK WebSocket consumer fell behind"))
            } catch (e: SerializationException) {
                fail(webSocket, IOException("Invalid PWK WebSocket payload"))
            } catch (e: IOException) {
                fail(webSocket, e)
            }
        }

        override fun onMessage(webSocket: WebSocket, bytes: ByteString) {
            fail(webSocket, IOException("Expected a text frame from the PWK WebSocket"))
        }

        override fun onClosing(webSocket: WebSocket, code: Int, reason: String) {
            commands?.stop()
            webSocket.close(1000, null)
        }

        override fun onClosed(webSocket: WebSocket, code: Int, reason: String) {
            fail(webSocket, IOException("PWK WebSocket closed ($code)" + if (reason.isBlank()) "" else ": $reason"))
        }

        override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) {
            val error = try {
                if (response != null) checkVersion(response)
                t
            } catch (e: IOException) {
                e
            }
            fail(webSocket, error)
        }
    })
    awaitClose {
        commands?.stop()
        socket.cancel()
    }
}.buffer(8)
