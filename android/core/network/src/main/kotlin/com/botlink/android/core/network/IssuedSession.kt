package com.botlink.android.core.network

/** A session the server just issued, before it is encrypted and stored. */
data class IssuedSession(val cookie: String, val baseUrl: String)
