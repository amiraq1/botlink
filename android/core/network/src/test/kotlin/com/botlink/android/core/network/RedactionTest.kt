package com.botlink.android.core.network

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class RedactionTest {
    @Test
    fun `cookie headers are replaced`() {
        assertEquals("Cookie: <redacted>", SanitizedLogging.line("Cookie: botlink_admin=secret-value"))
        assertEquals("Set-Cookie: <redacted>", SanitizedLogging.line("Set-Cookie: botlink_admin=secret-value"))
        assertEquals("Authorization: <redacted>", SanitizedLogging.line("Authorization: Bearer token"))
    }

    @Test
    fun `harmless headers are kept`() {
        val line = "Content-Type: application/json"
        assertEquals(line, SanitizedLogging.line(line))
    }

    @Test
    fun `a whole block is sanitised line by line`() {
        val block = "GET https://botlink.example/api/auth/me\nCookie: botlink_admin=secret-value\nAccept: */*"

        val sanitised = SanitizedLogging.block(block)

        assertFalse(sanitised.contains("secret-value"))
        assertTrue(sanitised.contains("Cookie: <redacted>"))
        assertTrue(sanitised.contains("Accept: */*"))
    }

    @Test
    fun `sensitive body keys are replaced`() {
        val body = """{"password":"hunter2","agentToken":"tok","ok":true}"""

        val sanitised = SanitizedLogging.body(body)

        assertFalse(sanitised.contains("hunter2"))
        assertFalse(sanitised.contains("tok"))
        assertTrue(sanitised.contains("\"password\":\"<redacted>\""))
        assertTrue(sanitised.contains("\"ok\":true"))
    }
}
