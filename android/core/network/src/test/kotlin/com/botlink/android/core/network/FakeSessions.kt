package com.botlink.android.core.network

/** Compare-and-clear semantics of the real store, without DataStore. */
internal class FakeSessions(var cookie: String?) : SessionSource {
    override suspend fun cookie(): String? = cookie

    override suspend fun clearIfMatches(attempted: String): Boolean {
        if (cookie != attempted) {
            return false
        }
        cookie = null
        return true
    }
}
