package com.botlink.android.core.network

/** What the server answered, before any endpoint-specific parsing. */
data class ApiResponse(val status: Int, val body: String?, val setCookies: List<String>)

sealed interface ApiResult<out T> {
    data class Success<T>(val value: T) : ApiResult<T>

    data class Failure(val error: ApiError) : ApiResult<Nothing>
}

/**
 * One error per behaviour the UI reacts to differently. A 3xx is not a network
 * glitch: with `followRedirects = false` it means the base URL is wrong or
 * something tried to move the credential, so it gets its own message.
 */
sealed interface ApiError {
    /** 401 with a cookie attached: the session was revoked or expired. */
    data object Unauthorized : ApiError

    /** 401 without a cookie: wrong password, not an expired session. */
    data object BadCredentials : ApiError

    /** 3xx on an authenticated call. Never followed. */
    data class Redirected(val status: Int) : ApiError

    data class RateLimited(val retryAfterSeconds: Long?) : ApiError

    data class Http(val status: Int, val serverMessage: String?) : ApiError

    data class Network(val reason: String) : ApiError

    /** The response body could not be decoded into the expected shape. */
    data class Malformed(val detail: String?) : ApiError
}
