package com.botlink.android

import com.botlink.android.core.datastore.session.SessionStore
import com.botlink.android.core.network.SessionSource
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock

/**
 * Read-and-compare is one locked operation, so a 401 from a request that was
 * sent before the last login cannot delete the session that login created.
 */
class StoreSessionSource(private val sessions: SessionStore) : SessionSource {
    private val mutex = Mutex()

    override suspend fun cookie(): String? = sessions.currentCookie()

    override suspend fun clearIfMatches(attempted: String): Boolean = mutex.withLock {
        if (sessions.currentCookie() != attempted) {
            return@withLock false
        }
        sessions.clear()
        true
    }
}
