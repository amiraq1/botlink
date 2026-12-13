package com.botlink.android.core.network

import io.ktor.http.Url

/**
 * The configured server, as three fields rather than a string.
 *
 * The cookie is attached only when scheme, host and port all match. Matching the
 * host alone would let `https://botlink.example:8443` receive a cookie issued by
 * the server on 443, and would attach a `Secure` cookie to a plaintext request.
 */
data class BaseUrl(val scheme: String, val host: String, val port: Int) {
    val isSecure: Boolean get() = scheme == HTTPS

    val origin: String get() = "$scheme://$host:$port"

    /** True when [url] is the same origin: scheme, host and port. */
    fun matches(url: Url): Boolean = scheme == url.protocol.name &&
        host.equals(url.host, ignoreCase = true) &&
        port == url.port

    companion object {
        private const val HTTP = "http"
        private const val HTTPS = "https"
        private const val HTTP_PREFIX = "http://"
        private const val HTTPS_PREFIX = "https://"

        fun parse(raw: String): BaseUrl? {
            // Ktor's Url() is lenient: "not a url" parses as http://localhost/.
            // Require the scheme to be written out, so a typo fails here instead
            // of silently pointing the client at the loopback interface.
            val trimmed = raw.trim().lowercase()
            if (!trimmed.startsWith(HTTP_PREFIX) && !trimmed.startsWith(HTTPS_PREFIX)) {
                return null
            }
            val url =
                try {
                    Url(raw)
                } catch (ignored: IllegalArgumentException) {
                    return null
                }
            val web = url.protocol.name == HTTP || url.protocol.name == HTTPS
            return if (web && url.host.isNotBlank()) {
                BaseUrl(url.protocol.name, url.host, url.port)
            } else {
                null
            }
        }
    }
}
