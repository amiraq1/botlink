package com.botlink.android.core.network

import java.util.concurrent.atomic.AtomicInteger
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class SessionExpiryHandlerTest {
    @Test
    fun `a stale 401 does not clear a newer session`() = runTest {
        val sessions = FakeSessions("new-cookie")
        val expired = AtomicInteger()
        val handler = SessionExpiryHandler(sessions) { expired.incrementAndGet() }

        val cleared = handler.onUnauthorized("old-cookie")

        assertFalse(cleared)
        assertEquals("new-cookie", sessions.cookie)
        assertEquals(0, expired.get())
    }

    @Test
    fun `two simultaneous reports expire the session once`() = runTest {
        val sessions = FakeSessions("same-cookie")
        val expired = AtomicInteger()
        val handler = SessionExpiryHandler(sessions) { expired.incrementAndGet() }
        val results = mutableListOf<Boolean>()

        coroutineScope {
            repeat(2) {
                launch {
                    val cleared = handler.onUnauthorized("same-cookie")
                    synchronized(results) { results.add(cleared) }
                }
            }
        }

        assertEquals(1, results.count { it })
        assertEquals(1, expired.get())
    }

    @Test
    fun `an empty cookie is ignored`() = runTest {
        val sessions = FakeSessions(null)
        val handler = SessionExpiryHandler(sessions) {}

        assertFalse(handler.onUnauthorized(""))
        assertTrue(sessions.cookie == null)
    }
}
