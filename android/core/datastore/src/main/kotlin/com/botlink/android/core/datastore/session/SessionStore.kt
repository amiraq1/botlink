package com.botlink.android.core.datastore.session

import androidx.datastore.core.DataStore
import androidx.datastore.preferences.core.Preferences
import androidx.datastore.preferences.core.edit
import androidx.datastore.preferences.core.stringPreferencesKey
import com.google.crypto.tink.shaded.protobuf.InvalidProtocolBufferException
import java.io.IOException
import java.security.GeneralSecurityException
import java.util.Base64
import javax.crypto.AEADBadTagException
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.serialization.SerializationException
import kotlinx.serialization.json.Json

/**
 * Stores one encrypted record in DataStore, and wipes **both** the record and
 * the Tink keyset when that record cannot be opened.
 *
 * A damaged keystore key, a restored backup from another device, or a truncated
 * file all end the same way: the session is unreadable, so it is deleted and the
 * caller is sent to the login screen. It never throws a security exception at
 * the UI and never leaves a half-readable session behind.
 */
class SessionStore(
    private val dataStore: DataStore<Preferences>,
    private val sealer: SessionSealer,
    private val wipeKeyMaterial: () -> Unit,
    private val onCorrupt: (String) -> Unit = {},
    private val json: Json = Json { ignoreUnknownKeys = true }
) {
    private val wipeMutex = Mutex()

    suspend fun load(): SessionLoad {
        val encoded =
            try {
                dataStore.data.first()[KEY_SESSION]
            } catch (ignored: IOException) {
                // A read error is not corruption: keep the key material and let
                // the caller show the offline state.
                onCorrupt("read_failed")
                return SessionLoad.SignedOut
            }
        if (encoded == null) {
            return SessionLoad.SignedOut
        }
        return try {
            SessionLoad.Active(decode(encoded))
        } catch (ignored: AEADBadTagException) {
            corrupt("aead_bad_tag")
        } catch (ignored: GeneralSecurityException) {
            corrupt("keyset")
        } catch (ignored: InvalidProtocolBufferException) {
            corrupt("keyset_protobuf")
        } catch (ignored: SerializationException) {
            corrupt("payload")
        } catch (ignored: IllegalArgumentException) {
            corrupt("base64")
        }
    }

    suspend fun save(session: Session) {
        val plaintext = json.encodeToString(Session.serializer(), session).toByteArray(Charsets.UTF_8)
        val sealed = Base64.getEncoder().encodeToString(sealer.seal(plaintext))
        dataStore.edit { it[KEY_SESSION] = sealed }
    }

    /** Removes the record and the key material. Safe to call more than once. */
    suspend fun clear() {
        wipe()
    }

    /** The cookie in the current session, or null. */
    suspend fun currentCookie(): String? = (load() as? SessionLoad.Active)?.session?.cookie

    private fun decode(encoded: String): Session {
        val plaintext = sealer.open(Base64.getDecoder().decode(encoded))
        return json.decodeFromString(Session.serializer(), plaintext.toString(Charsets.UTF_8))
    }

    private suspend fun corrupt(reason: String): SessionLoad {
        onCorrupt(reason)
        wipe()
        return SessionLoad.Corrupt
    }

    private suspend fun wipe() {
        wipeMutex.withLock {
            runCatching { dataStore.edit { it.clear() } }
                .onFailure { onCorrupt("clear_failed") }
            runCatching { wipeKeyMaterial() }
                .onFailure { onCorrupt("keyset_wipe_failed") }
        }
    }

    private companion object {
        val KEY_SESSION = stringPreferencesKey("session")
    }
}
