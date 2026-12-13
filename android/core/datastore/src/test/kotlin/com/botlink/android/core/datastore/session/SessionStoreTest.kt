package com.botlink.android.core.datastore.session

import androidx.datastore.core.handlers.ReplaceFileCorruptionHandler
import androidx.datastore.preferences.core.PreferenceDataStoreFactory
import androidx.datastore.preferences.core.emptyPreferences
import java.io.File
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicInteger
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.test.runTest
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class SessionStoreTest {
    private val scopes = mutableListOf<CoroutineScope>()
    private val dir: File =
        java.nio.file.Files.createTempDirectory("botlink-session").toFile()

    private val sample =
        Session(
            cookie = "cookie-value-that-must-not-leak",
            baseUrl = "https://botlink.example",
            savedAtMs = 1_700_000_000_000
        )

    @After
    fun tearDown() {
        scopes.forEach { it.cancel() }
        dir.deleteRecursively()
    }

    @Test
    fun `saves and loads an encrypted session`() = runTest {
        val store = store(AesGcmSealer())

        store.save(sample)

        assertEquals(SessionLoad.Active(sample), store.load())
        assertEquals(sample.cookie, store.currentCookie())
    }

    @Test
    fun `clear removes the record and wipes the key material`() = runTest {
        val wipes = AtomicInteger()
        val store = store(AesGcmSealer(), wipes = wipes)

        store.save(sample)
        store.clear()

        assertEquals(SessionLoad.SignedOut, store.load())
        assertEquals(1, wipes.get())

        store.clear()
        assertEquals(2, wipes.get())
        assertNull(store.currentCookie())
    }

    @Test
    fun `the cookie never appears in the DataStore file`() = runTest {
        val store = store(AesGcmSealer())

        store.save(sample)

        val raw = dataStoreFile().readBytes().toString(Charsets.ISO_8859_1)
        assertFalse(raw.contains(sample.cookie))
        assertFalse(raw.contains("botlink.example"))
    }

    @Test
    fun `a session sealed with another key is treated as corrupt and wiped`() = runTest {
        val wipes = AtomicInteger()
        // One DataStore instance: two instances on the same file are an error,
        // so the rotation is simulated with a second sealer, not a second store.
        val dataStore = newDataStore()
        val writer =
            SessionStore(
                dataStore = dataStore,
                sealer = AesGcmSealer(),
                wipeKeyMaterial = { wipes.incrementAndGet() }
            )
        writer.save(sample)

        val reasons = mutableListOf<String>()
        val reader =
            SessionStore(
                dataStore = dataStore,
                sealer = AesGcmSealer(),
                wipeKeyMaterial = { wipes.incrementAndGet() },
                onCorrupt = { reasons.add(it) }
            )

        assertEquals(SessionLoad.Corrupt, reader.load())
        assertTrue(wipes.get() > 0)
        assertEquals(listOf("aead_bad_tag"), reasons)
        assertEquals(SessionLoad.SignedOut, reader.load())
    }

    @Test
    fun `a damaged DataStore file is replaced and the keyset wiped`() = runTest {
        val wiped = AtomicBoolean()
        dataStoreFile().parentFile?.mkdirs()
        dataStoreFile().writeBytes(byteArrayOf(0x7F, 0x00, 0x01, 0x02))

        val scope = newScope()
        val dataStore =
            PreferenceDataStoreFactory.create(
                corruptionHandler =
                ReplaceFileCorruptionHandler {
                    wiped.set(true)
                    emptyPreferences()
                },
                scope = scope,
                produceFile = { dataStoreFile() }
            )
        val store =
            SessionStore(
                dataStore = dataStore,
                sealer = AesGcmSealer(),
                wipeKeyMaterial = { wiped.set(true) }
            )

        assertEquals(SessionLoad.SignedOut, store.load())
        assertTrue("corruption handler did not run", wiped.get())
    }

    private fun store(
        sealer: SessionSealer,
        wipes: AtomicInteger = AtomicInteger(),
        onCorrupt: (String) -> Unit = {}
    ): SessionStore {
        return SessionStore(
            dataStore = newDataStore(),
            sealer = sealer,
            wipeKeyMaterial = { wipes.incrementAndGet() },
            onCorrupt = onCorrupt
        )
    }

    private fun newScope(): CoroutineScope = CoroutineScope(Dispatchers.IO + SupervisorJob()).also { scopes.add(it) }

    private fun newDataStore() =
        PreferenceDataStoreFactory.create(
            scope = newScope(),
            produceFile = {
                dataStoreFile().also { it.parentFile?.mkdirs() }
            }
        )

    private fun dataStoreFile(): File =
        File(File(dir, SessionStorage.DATASTORE_DIR), SessionStorageNames.DATASTORE_FILE)
}

/**
 * A plain AES-256-GCM sealer standing in for Tink: the unit test must not need
 * the Android Keystore, and a wrong key must still throw AEADBadTagException.
 */
private class AesGcmSealer : SessionSealer {
    private val key: SecretKey = KeyGenerator.getInstance("AES").apply { init(256) }.generateKey()

    override fun seal(plaintext: ByteArray): ByteArray {
        val cipher = Cipher.getInstance(CIPHER)
        cipher.init(Cipher.ENCRYPT_MODE, key)
        cipher.updateAAD(SESSION_AAD)
        return cipher.iv + cipher.doFinal(plaintext)
    }

    override fun open(ciphertext: ByteArray): ByteArray {
        val cipher = Cipher.getInstance(CIPHER)
        val iv = ciphertext.copyOfRange(0, IV_BYTES)
        cipher.init(Cipher.DECRYPT_MODE, key, GCMParameterSpec(TAG_BITS, iv))
        cipher.updateAAD(SESSION_AAD)
        return cipher.doFinal(ciphertext.copyOfRange(IV_BYTES, ciphertext.size))
    }

    private companion object {
        const val CIPHER = "AES/GCM/NoPadding"
        const val IV_BYTES = 12
        const val TAG_BITS = 128
    }
}
