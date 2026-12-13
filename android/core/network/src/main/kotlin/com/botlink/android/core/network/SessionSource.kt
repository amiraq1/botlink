package com.botlink.android.core.network

import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock

/**
 * The cookie the network layer may send, and the only way it may delete it.
 *
 * `clearIfMatches` is a compare-and-clear: a slow request that comes back 401
 * must not delete a session that was created after it was sent. The data layer
 * implements the comparison, so the check and the clear are one operation.
 */
interface SessionSource {
    suspend fun cookie(): String?

    /** Clears the stored cookie only if it still equals [attempted]. */
    suspend fun clearIfMatches(attempted: String): Boolean
}

/**
 * Ends a session exactly once, whatever reported it.
 *
 * An HTTP 401 and an SSE `unauthorized` frame are the same event: the server no
 * longer accepts this cookie. Both call [onUnauthorized]. Stale reports are
 * ignored by the compare-and-clear in [SessionSource], and the mutex makes two
 * simultaneous reports produce one navigation to the login screen.
 */
class SessionExpiryHandler(private val sessions: SessionSource, private val onExpired: () -> Unit) {
    private val mutex = Mutex()

    /** True only when this call cleared the session. */
    suspend fun onUnauthorized(attemptedCookie: String): Boolean = mutex.withLock {
        if (attemptedCookie.isBlank()) {
            return@withLock false
        }
        if (sessions.clearIfMatches(attemptedCookie)) {
            onExpired()
            true
        } else {
            false
        }
    }
}
