package com.botlink.android.core.network

import io.ktor.client.HttpClient
import io.ktor.client.engine.okhttp.OkHttp
import io.ktor.client.plugins.HttpTimeout
import io.ktor.client.plugins.logging.LogLevel
import io.ktor.client.plugins.logging.Logger
import io.ktor.client.plugins.logging.Logging

/**
 * Builds the one Ktor client the app uses.
 *
 * `followRedirects = false` is a security setting, not a preference: a 3xx on an
 * authenticated call is either a bad base URL or an attempt to move the cookie,
 * and both must be visible errors.
 *
 * Logging is headers-only and sanitised, and the app passes `logHeaders = true`
 * only for debug builds.
 */
object BotlinkHttpClientFactory {
    fun create(logHeaders: Boolean = false): HttpClient = HttpClient(OkHttp) {
        expectSuccess = false
        followRedirects = false
        install(HttpTimeout) {
            connectTimeoutMillis = CONNECT_TIMEOUT_MS
            requestTimeoutMillis = REQUEST_TIMEOUT_MS
            socketTimeoutMillis = SOCKET_TIMEOUT_MS
        }
        if (logHeaders) {
            install(Logging) {
                level = LogLevel.HEADERS
                logger =
                    object : Logger {
                        override fun log(message: String) {
                            println(SanitizedLogging.block(message))
                        }
                    }
            }
        }
    }

    private const val CONNECT_TIMEOUT_MS = 10_000L
    private const val SOCKET_TIMEOUT_MS = 15_000L
    private const val REQUEST_TIMEOUT_MS = 20_000L
}
