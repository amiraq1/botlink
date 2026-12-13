package com.botlink.android.core.datastore.session

import android.content.Context
import androidx.datastore.core.handlers.ReplaceFileCorruptionHandler
import androidx.datastore.preferences.core.PreferenceDataStoreFactory
import androidx.datastore.preferences.core.emptyPreferences
import java.io.File
import kotlinx.coroutines.CoroutineScope

/** Seals with the Keystore-wrapped keyset on every call, so a wiped key heals. */
internal class KeystoreSessionSealer(private val keys: SessionKeyStore) : SessionSealer {
    override fun seal(plaintext: ByteArray): ByteArray = keys.aead().encrypt(plaintext, SESSION_AAD)

    override fun open(ciphertext: ByteArray): ByteArray = keys.aead().decrypt(ciphertext, SESSION_AAD)
}

/** Creates the encrypted session store from an Android context. */
object SessionStorage {
    const val DATASTORE_DIR = "datastore"

    fun create(
        context: Context,
        scope: CoroutineScope,
        onCorrupt: (String) -> Unit = {},
        onTier: (KeyTier) -> Unit = {}
    ): SessionStore {
        val keys = SessionKeyStore(context, onTier)
        val dataStore =
            PreferenceDataStoreFactory.create(
                // A truncated or foreign DataStore file is replaced with an empty
                // one. The keyset goes too: a record that survived the wipe
                // cannot be opened without it, which is the point.
                corruptionHandler =
                ReplaceFileCorruptionHandler {
                    keys.wipe()
                    emptyPreferences()
                },
                scope = scope,
                produceFile = {
                    File(context.filesDir, "$DATASTORE_DIR/${SessionStorageNames.DATASTORE_FILE}")
                }
            )
        return SessionStore(
            dataStore = dataStore,
            sealer = KeystoreSessionSealer(keys),
            wipeKeyMaterial = keys::wipe,
            onCorrupt = onCorrupt
        )
    }
}
