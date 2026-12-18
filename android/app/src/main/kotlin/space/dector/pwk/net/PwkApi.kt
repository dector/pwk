package space.dector.pwk.net

import java.io.IOException
import java.net.URI
import java.net.URISyntaxException
import java.util.concurrent.TimeUnit
import kotlin.coroutines.resume
import kotlin.coroutines.resumeWithException
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.serialization.SerializationException
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.decodeFromJsonElement
import okhttp3.Call
import okhttp3.Callback
import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import okhttp3.ResponseBody

class PwkApi(serverUrl: String) {
    private val root = parseBaseUrl(serverUrl)
    val baseUrl: String = root.toString().trimEnd('/')

    suspend fun listHuddles(): List<Huddle> {
        val url = root.newBuilder().addPathSegments("v2/huddles").build()
        return execute(pwkRequest(url).build(), limit = 8L shl 20) { _, body ->
            wireJson.decodeFromString<HuddleListFrame>(body).items.map(HuddleListItem::toModel)
        }
    }

    internal suspend fun createHuddle(cwd: String): CreatedHuddleFrame {
        val url = root.newBuilder().addPathSegment("huddles").build()
        val body = wireJson.encodeToString(CreateHuddleFrame(cwd)).toRequestBody(JSON_MEDIA_TYPE)
        val request = pwkRequest(url).post(body).build()
        return execute(request, limit = 64L shl 10, expectedStatus = 201) { _, payload ->
            wireJson.decodeFromString<CreatedHuddleFrame>(payload).also {
                if (it.uid.isBlank() || it.uid == "." || it.uid == "..") throw IOException("Invalid huddle UID")
            }
        }
    }

    suspend fun archiveHuddle(uid: String) {
        val request = pwkRequest(huddleRoute(uid, "archive")).post("".toRequestBody()).build()
        execute(request, limit = 1L shl 20) { _, _ -> Unit }
    }

    suspend fun getDraft(uid: String): DraftVersion =
        execute(pwkRequest(huddleRoute(uid, "draft")).build(), limit = DRAFT_LIMIT) { _, body ->
            decodeDraft(body)
        }

    suspend fun putDraft(uid: String, baseRevision: Long, text: String): DraftWrite {
        val body = wireJson.encodeToString(DraftPutFrame(baseRevision, text)).toRequestBody(JSON_MEDIA_TYPE)
        val request = pwkRequest(huddleRoute(uid, "draft")).put(body).build()
        return execute(request, limit = DRAFT_LIMIT, allowConflict = true) { status, payload ->
            DraftWrite(decodeDraft(payload), conflict = status == 409)
        }
    }

    // The upgrade itself subscribes to this huddle; there is no separate subscribe command.
    fun chat(uid: String): ChatConnection =
        ChatConnection(client, pwkRequest(huddleRoute(uid, "connect")).build())

    fun huddleStatuses(): Flow<Map<String, HuddleStatus>> {
        val url = root.newBuilder().addPathSegments("huddles/status").build()
        return socketEvents(client, pwkRequest(url).build()) { frame ->
            // The snapshot and activity updates carry full lists; queue deltas do not.
            frame["activity"]?.let { wireJson.decodeFromJsonElement<HuddleActivityFrame?>(it)?.statuses() }
        }
    }

    fun notifications(): Flow<Notice> {
        val url = root.newBuilder().addPathSegments("v2/notifications")
            .addQueryParameter("type", "reply_ready")
            .addQueryParameter("type", "run_failed")
            .build()
        return socketEvents(client, pwkRequest(url).build()) { frame ->
            when (val type = frame.eventType()) {
                "reply_ready", "run_failed" -> wireJson.decodeFromJsonElement<NoticeFrame>(frame).let {
                    Notice(it.id, it.huddleUid, it.title, type)
                }
                else -> null
            }
        }
    }

    private fun huddleRoute(uid: String, route: String): HttpUrl {
        // OkHttp normalizes dot segments instead of treating them as IDs.
        require(uid.isNotEmpty() && uid != "." && uid != "..") { "Invalid huddle UID" }
        return root.newBuilder().addPathSegment("huddles").addPathSegment(uid).addPathSegment(route).build()
    }

    private suspend fun <T> execute(
        request: Request,
        limit: Long,
        allowConflict: Boolean = false,
        expectedStatus: Int = 200,
        decode: (Int, String) -> T,
    ): T = suspendCancellableCoroutine { continuation ->
        val call = client.newCall(request)
        call.timeout().timeout(10, TimeUnit.SECONDS)
        continuation.invokeOnCancellation { call.cancel() }
        call.enqueue(object : Callback {
            override fun onFailure(call: Call, e: IOException) = continuation.resumeWithException(e)

            override fun onResponse(call: Call, response: Response) {
                val value = try {
                    response.use {
                        checkVersion(it)
                        if (it.code != expectedStatus && !(allowConflict && it.code == 409)) throw httpError(it)
                        decode(it.code, it.body.readLimited(limit))
                    }
                } catch (e: SerializationException) {
                    continuation.resumeWithException(IOException("Invalid PWK HTTP payload"))
                    return
                } catch (e: IOException) {
                    continuation.resumeWithException(e)
                    return
                }
                continuation.resume(value)
            }
        })
    }

    private companion object {
        val client = OkHttpClient.Builder()
            .followRedirects(false)
            .followSslRedirects(false)
            .retryOnConnectionFailure(false)
            .pingInterval(30, TimeUnit.SECONDS)
            .build()
    }
}

private const val VERSION_HEADER = "PWK-Protocol-Version"
private const val PROTOCOL_VERSION = "1"
private const val MAX_DRAFT_BYTES = 64 * 1024
private const val DRAFT_LIMIT = 6L * MAX_DRAFT_BYTES + 1024
private val JSON_MEDIA_TYPE = "application/json".toMediaType()

private fun parseBaseUrl(input: String): HttpUrl {
    val text = input.trim()
    val uri = try {
        URI(text)
    } catch (_: URISyntaxException) {
        null
    }
    val authority = uri?.rawAuthority
    val url = text.toHttpUrlOrNull()
    require(url != null && uri != null && !authority.isNullOrEmpty() && '@' !in authority &&
        uri.rawQuery == null && uri.rawFragment == null
    ) { "PWK server URL must be an HTTP(S) URL without credentials, a query, or a fragment" }
    val path = url.encodedPath.trimEnd('/').ifEmpty { "/" }
    return url.newBuilder().encodedPath(path).build()
}

private fun pwkRequest(url: HttpUrl) = Request.Builder().url(url).header(VERSION_HEADER, PROTOCOL_VERSION)

internal fun checkVersion(response: Response) {
    if (response.headers.values(VERSION_HEADER) != listOf(PROTOCOL_VERSION)) {
        throw IOException("Expected $VERSION_HEADER: $PROTOCOL_VERSION from the server (HTTP ${response.code})")
    }
}

private fun ResponseBody.readLimited(limit: Long): String {
    val source = source()
    if (source.request(limit + 1)) throw IOException("PWK response exceeds $limit bytes")
    return source.readUtf8()
}

private fun decodeDraft(body: String): DraftVersion {
    val version = wireJson.decodeFromString<DraftVersion>(body)
    if (version.revision < 0 || version.text.encodeToByteArray().size > MAX_DRAFT_BYTES ||
        version.text.any { it != '\n' && it.isISOControl() }
    ) throw IOException("Invalid PWK draft response")
    return version
}

@Serializable
private data class Problem(val error: String)

private fun httpError(response: Response): IOException {
    val detail = runCatching { wireJson.decodeFromString<Problem>(response.body.readLimited(64L shl 10)).error }.getOrNull()
    return IOException("PWK request failed (HTTP ${response.code})" + if (detail.isNullOrBlank()) "" else ": $detail")
}
