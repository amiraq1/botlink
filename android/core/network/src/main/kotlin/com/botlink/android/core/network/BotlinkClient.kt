package com.botlink.android.core.network

import io.ktor.client.HttpClient
import io.ktor.client.plugins.HttpRequestTimeoutException
import io.ktor.client.request.request
import io.ktor.client.request.setBody
import io.ktor.client.statement.HttpResponse
import io.ktor.client.statement.bodyAsText
import io.ktor.http.ContentType
import io.ktor.http.HttpHeaders
import io.ktor.http.HttpMethod
import io.ktor.http.Url
import io.ktor.http.content.TextContent
import java.io.IOException
import kotlinx.coroutines.CancellationException
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive

/**
 * The only way this app talks HTTP.
 *
 * Policy enforced here, not at the call sites:
 * - no `Origin` and no `Sec-Fetch-Site`, ever. The server treats a foreign
 *   `Origin` as a hard 403; a native client never sends one.
 * - the session cookie goes out only when scheme, host and port match [baseUrl].
 * - redirects are never followed: a 3xx is reported as an error.
 * - 401 with a cookie attached clears the session through the compare-and-clear
 *   in [SessionExpiryHandler]; 401 without a cookie is a wrong password.
 */
class BotlinkClient(
    private val http: HttpClient,
    val baseUrl: BaseUrl,
    private val sessions: SessionSource,
    private val expiry: SessionExpiryHandler,
    private val json: Json = Json { ignoreUnknownKeys = true }
) {
    suspend fun send(method: HttpMethod, path: String, body: String? = null): ApiResult<ApiResponse> {
        val target = baseUrl.origin + "/" + path.trimStart('/')
        val cookie = if (sameOrigin(target)) sessions.cookie() else null
        val response =
            try {
                perform(method, target, body, cookie)
            } catch (e: CancellationException) {
                throw e
            } catch (e: HttpRequestTimeoutException) {
                return ApiResult.Failure(ApiError.Network(e.message ?: "timeout"))
            } catch (e: IOException) {
                return ApiResult.Failure(ApiError.Network(e.message ?: "io"))
            }
        return interpret(response, cookie)
    }

    private suspend fun perform(method: HttpMethod, target: String, body: String?, cookie: String?): HttpResponse =
        http.request(target) {
            this.method = method
            headers.remove(HttpHeaders.Origin)
            headers.remove(SEC_FETCH_SITE)
            if (body != null) {
                // TextContent, not setBody(String): a bare String body is sent
                // as text/plain, and the server expects application/json.
                setBody(TextContent(body, ContentType.Application.Json))
            }
            if (cookie != null) {
                headers.append(HttpHeaders.Cookie, "$COOKIE_NAME=$cookie")
            }
        }

    private suspend fun interpret(response: HttpResponse, cookie: String?): ApiResult<ApiResponse> {
        val status = response.status.value
        val text = readBody(response)
        return when {
            status == UNAUTHORIZED -> unauthorized(cookie)
            status in REDIRECT_RANGE -> ApiResult.Failure(ApiError.Redirected(status))
            status == TOO_MANY_REQUESTS ->
                ApiResult.Failure(
                    ApiError.RateLimited(response.headers[HttpHeaders.RetryAfter]?.toLongOrNull())
                )
            status >= 400 -> ApiResult.Failure(ApiError.Http(status, serverError(text)))
            else ->
                ApiResult.Success(
                    ApiResponse(
                        status = status,
                        body = text,
                        setCookies = response.headers.getAll(HttpHeaders.SetCookie) ?: emptyList()
                    )
                )
        }
    }

    private suspend fun readBody(response: HttpResponse): String? = try {
        response.bodyAsText()
    } catch (ignored: IOException) {
        null
    }

    private fun sameOrigin(target: String): Boolean = try {
        baseUrl.matches(Url(target))
    } catch (ignored: IllegalArgumentException) {
        false
    }

    private suspend fun unauthorized(cookie: String?): ApiResult.Failure {
        if (cookie == null) {
            return ApiResult.Failure(ApiError.BadCredentials)
        }
        expiry.onUnauthorized(cookie)
        return ApiResult.Failure(ApiError.Unauthorized)
    }

    private fun serverError(text: String?): String? = text?.let {
        runCatching {
            json.parseToJsonElement(it).jsonObject["error"]?.jsonPrimitive?.content
        }.getOrNull()
    }

    private companion object {
        const val COOKIE_NAME = "botlink_admin"
        const val SEC_FETCH_SITE = "Sec-Fetch-Site"
        const val UNAUTHORIZED = 401
        const val TOO_MANY_REQUESTS = 429
        val REDIRECT_RANGE = 300..399
    }
}
