package com.botlink.android.core.datastore.session

import kotlinx.serialization.Serializable

/**
 * The one secret this app persists: the admin session cookie, bound to the base
 * URL it was issued for.
 *
 * The cookie is opaque (`base64url(exp).base64url(id).base64url(mac)`). The
 * client never parses it to decide whether a session is valid — expiry is
 * observed only as a 401 or an SSE `unauthorized` frame.
 */
@Serializable
data class Session(val cookie: String, val baseUrl: String, val savedAtMs: Long)

/**
 * Result of a read. `Corrupt` is separate from `SignedOut` so the caller can
 * show one short "session ended" message instead of silently pretending the
 * user never signed in.
 */
sealed interface SessionLoad {
    data class Active(val session: Session) : SessionLoad

    data object SignedOut : SessionLoad

    data object Corrupt : SessionLoad
}

/** Stable on-disk names. The backup rules must list these paths verbatim. */
object SessionStorageNames {
    /** `datastore/botlink_session.preferences_pb` under the app files directory. */
    const val DATASTORE_FILE = "botlink_session.preferences_pb"

    /** SharedPreferences file `shared_prefs/botlink_session_keys.xml`. */
    const val KEY_PREF_FILE = "botlink_session_keys"

    /** Key alias in the Android Keystore that wraps the keyset. */
    const val KEY_ALIAS = "botlink_session_master"
}
