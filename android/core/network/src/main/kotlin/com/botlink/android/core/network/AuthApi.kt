package com.botlink.android.core.network

import io.ktor.http.HttpMethod
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.Json

/**
 * The `/api/auth` endpoints from `docs/protocol/admin-api/openapi.json`.
 *
 * There is no refresh endpoint: the cookie is HMAC-signed server-side and the
 * client treats it as opaque. Expiry appears only as a 401.
 */
class AuthApi(
    private val client: BotlinkClient,
    private val json: Json = Json { ignoreUnknownKeys = true },
    private val clock: () -> Long = System::currentTimeMillis
) {
    suspend fun login(password: String): ApiResult<IssuedSession> {
        val payload = json.encodeToString(LoginRequest.serializer(), LoginRequest(password))
        return when (val result = client.send(HttpMethod.Post, "/api/auth/login", payload)) {
            is ApiResult.Failure -> result
            is ApiResult.Success -> {
                val cookie = cookieValue(result.value.setCookies, COOKIE_NAME)
                if (cookie.isNullOrBlank()) {
                    ApiResult.Failure(ApiError.Http(result.value.status, "no session cookie"))
                } else {
                    ApiResult.Success(IssuedSession(cookie, client.baseUrl.origin))
                }
            }
        }
    }

    suspend fun logout(): ApiResult<Unit> = when (val result = client.send(HttpMethod.Post, "/api/auth/logout")) {
        is ApiResult.Failure -> result
        is ApiResult.Success -> ApiResult.Success(Unit)
    }

    suspend fun me(): ApiResult<Boolean> = when (val result = client.send(HttpMethod.Get, "/api/auth/me")) {
        is ApiResult.Failure -> result
        is ApiResult.Success -> {
            val authenticated =
                runCatching {
                    json.decodeFromString(AuthMe.serializer(), result.value.body.orEmpty()).authenticated
                }.getOrDefault(false)
            ApiResult.Success(authenticated)
        }
    }

    /** Milliseconds since the epoch, used to stamp a stored session. */
    fun now(): Long = clock()

    @Serializable
    private data class LoginRequest(val password: String)

    @Serializable
    private data class AuthMe(val authenticated: Boolean)

    private companion object {
        const val COOKIE_NAME = "botlink_admin"
    }
}

/**
 * `botlink_admin=value; Path=/; HttpOnly` → `value`.
 *
 * The cookie is parsed only to be stored and replayed. Nothing about its
 * structure is interpreted.
 */
internal fun cookieValue(setCookies: List<String>, name: String): String? {
    for (header in setCookies) {
        val pair = header.substringBefore(';').trim()
        if (pair.startsWith("$name=")) {
            val value = pair.substringAfter('=', "").trim()
            return value.ifEmpty { null }
        }
    }
    return null
}
