package com.botlink.android.core.network

/**
 * Redaction for the debug logger.
 *
 * Release builds install no logger at all. Debug builds log headers only, and
 * every line goes through [line]: a `Cookie`, `Set-Cookie` or `Authorization`
 * header is replaced, never printed. Request bodies are reduced to key names by
 * [body] for the same reason.
 */
object SanitizedLogging {
    const val REDACTED = "<redacted>"

    private val SENSITIVE_HEADERS =
        setOf("cookie", "set-cookie", "authorization", "proxy-authorization")

    private val SENSITIVE_KEYS =
        setOf("password", "agenttoken", "agent_token", "cookie", "authorization")

    /** Sanitises a whole log block, one line at a time. */
    fun block(message: String): String = message.lines().joinToString("\n") { line(it) }

    /** `Cookie: botlink_admin=abc` → `Cookie: <redacted>`. */
    fun line(text: String): String {
        val separator = text.indexOf(':')
        if (separator <= 0) {
            return text
        }
        val name = text.substring(0, separator).trim().lowercase()
        return if (name in SENSITIVE_HEADERS) {
            "${text.substring(0, separator)}: $REDACTED"
        } else {
            text
        }
    }

    /** `{"password":"x","ok":true}` → `{"password":"<redacted>","ok":true}`. */
    fun body(text: String): String {
        var result = text
        for (key in SENSITIVE_KEYS) {
            result = replaceJsonValue(result, key)
        }
        return result
    }

    private fun replaceJsonValue(text: String, key: String): String {
        val marker = "\"$key\""
        val builder = StringBuilder(text)
        var index = builder.indexOf(marker, 0, ignoreCase = true)
        while (index >= 0) {
            val span = valueSpan(builder, index + marker.length)
            if (span == null) {
                return builder.toString()
            }
            builder.replace(span.first, span.second + 1, "\"$REDACTED\"")
            index = builder.indexOf(marker, span.second + 1, ignoreCase = true)
        }
        return builder.toString()
    }

    /** Start and end index of the string value that follows a key. */
    private fun valueSpan(builder: StringBuilder, from: Int): Pair<Int, Int>? {
        val colon = builder.indexOf(":", from)
        if (colon < 0) {
            return null
        }
        val start = builder.indexOf("\"", colon)
        if (start < 0) {
            return null
        }
        val end = builder.indexOf("\"", start + 1)
        return if (end < 0) null else start to end
    }
}
