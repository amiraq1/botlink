package com.botlink.android.core.datastore.session

import android.content.Context
import android.content.SharedPreferences
import android.os.Build
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyInfo
import android.security.keystore.KeyProperties
import android.security.keystore.StrongBoxUnavailableException
import com.google.crypto.tink.Aead
import com.google.crypto.tink.CleartextKeysetHandle
import com.google.crypto.tink.JsonKeysetReader
import com.google.crypto.tink.JsonKeysetWriter
import com.google.crypto.tink.KeysetHandle
import com.google.crypto.tink.aead.AeadKeyTemplates
import com.google.crypto.tink.shaded.protobuf.InvalidProtocolBufferException
import java.io.ByteArrayOutputStream
import java.io.IOException
import java.security.GeneralSecurityException
import java.security.KeyStore
import java.security.ProviderException
import java.util.Base64
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.SecretKeyFactory
import javax.crypto.spec.GCMParameterSpec

/**
 * The Tink AEAD keyset, wrapped by a key that never leaves the Android Keystore.
 *
 * The keyset (a random AES-256-GCM key) is generated once, serialised in memory,
 * encrypted with the Keystore key, and only the ciphertext is written to
 * SharedPreferences. No plaintext key material reaches disk.
 *
 * Tier selection: StrongBox is requested only when API >= 28 **and** the device
 * reports `FEATURE_STRONGBOX_KEYSTORE`. A `StrongBoxUnavailableException` or a
 * `ProviderException` from the provider falls back to a TEE-backed key, and the
 * tier that actually won is recorded so Settings can report a software-only
 * device instead of pretending it is hardware-backed.
 */
class SessionKeyStore(context: Context, private val onTier: (KeyTier) -> Unit = {}) {
    private val prefs: SharedPreferences =
        context.getSharedPreferences(SessionStorageNames.KEY_PREF_FILE, Context.MODE_PRIVATE)
    private val keyStore: KeyStore = KeyStore.getInstance(ANDROID_KEYSTORE).apply { load(null) }
    private val sdkInt: Int = Build.VERSION.SDK_INT
    private val strongBoxFeature: Boolean =
        context.packageManager.hasSystemFeature(STRONGBOX_FEATURE)
    private val lock = Any()

    fun aead(): Aead = synchronized(lock) { loadOrCreate() }

    /** Deletes the wrapped keyset and the Keystore key. Safe to call twice. */
    fun wipe() {
        synchronized(lock) { wipeLocked() }
    }

    private fun loadOrCreate(): Aead {
        val stored = prefs.getString(KEY_WRAPPED_KEYSET, null)
        if (stored != null) {
            try {
                return openKeyset(stored)
            } catch (ignored: InvalidProtocolBufferException) {
                wipeLocked()
            } catch (ignored: GeneralSecurityException) {
                wipeLocked()
            } catch (ignored: IOException) {
                wipeLocked()
            } catch (ignored: IllegalArgumentException) {
                wipeLocked()
            }
        }
        return createKeyset()
    }

    private fun openKeyset(stored: String): Aead {
        val wrapped = Base64.getDecoder().decode(stored)
        val plaintext = unwrap(wrapped)
        val handle = CleartextKeysetHandle.read(JsonKeysetReader.withBytes(plaintext))
        return handle.getPrimitive(Aead::class.java)
    }

    private fun createKeyset(): Aead {
        val (master, tier) = createMasterKey()
        val handle = KeysetHandle.generateNew(AeadKeyTemplates.AES256_GCM)
        val serialized =
            ByteArrayOutputStream().also { out ->
                CleartextKeysetHandle.write(handle, JsonKeysetWriter.withOutputStream(out))
            }.toByteArray()
        prefs.edit()
            .putString(KEY_WRAPPED_KEYSET, Base64.getEncoder().encodeToString(wrap(master, serialized)))
            .putString(KEY_TIER, tier.label)
            .apply()
        onTier(tier)
        return handle.getPrimitive(Aead::class.java)
    }

    private fun createMasterKey(): Pair<SecretKey, KeyTier> {
        // StrongBoxUnavailableException and ProviderException are unrelated to
        // GeneralSecurityException, so the shared type is Exception.
        var last: Exception? = null
        for (tier in KeyTierPolicy.candidates(sdkInt, strongBoxFeature)) {
            try {
                return generate(tier) to actualTier(tier)
            } catch (e: StrongBoxUnavailableException) {
                last = e
            } catch (e: ProviderException) {
                last = e
            }
        }
        throw checkNotNull(last) { "Keymaster rejected every key tier" }
    }

    private fun generate(tier: KeyTier): SecretKey {
        if (keyStore.containsAlias(SessionStorageNames.KEY_ALIAS)) {
            keyStore.deleteEntry(SessionStorageNames.KEY_ALIAS)
        }
        val spec =
            KeyGenParameterSpec.Builder(
                SessionStorageNames.KEY_ALIAS,
                KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT
            )
                .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
                .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
                .setKeySize(KEY_BITS)
                .setUserAuthenticationRequired(false)
                .apply {
                    if (tier == KeyTier.StrongBox) {
                        setIsStrongBoxBacked(true)
                    }
                }
                .build()
        val generator = KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, ANDROID_KEYSTORE)
        generator.init(spec)
        return generator.generateKey()
    }

    private fun actualTier(requested: KeyTier): KeyTier {
        val info =
            try {
                keyInfo()
            } catch (ignored: GeneralSecurityException) {
                return requested
            }
        if (!info.isInsideSecureHardware) {
            return KeyTier.Software
        }
        return if (requested == KeyTier.StrongBox) KeyTier.StrongBox else KeyTier.Tee
    }

    private fun keyInfo(): KeyInfo {
        val key =
            keyStore.getKey(SessionStorageNames.KEY_ALIAS, null) as SecretKey
        val factory = SecretKeyFactory.getInstance(key.algorithm, ANDROID_KEYSTORE)
        return factory.getKeySpec(key, KeyInfo::class.java) as KeyInfo
    }

    private fun wrap(master: SecretKey, plaintext: ByteArray): ByteArray {
        val cipher = Cipher.getInstance(CIPHER)
        cipher.init(Cipher.ENCRYPT_MODE, master)
        val sealed = cipher.doFinal(plaintext)
        return byteArrayOf(cipher.iv.size.toByte()) + cipher.iv + sealed
    }

    private fun unwrap(wrapped: ByteArray): ByteArray {
        val ivSize = wrapped.first().toInt()
        val iv = wrapped.copyOfRange(1, 1 + ivSize)
        val body = wrapped.copyOfRange(1 + ivSize, wrapped.size)
        val master = keyStore.getKey(SessionStorageNames.KEY_ALIAS, null) as SecretKey
        val cipher = Cipher.getInstance(CIPHER)
        cipher.init(Cipher.DECRYPT_MODE, master, GCMParameterSpec(TAG_BITS, iv))
        return cipher.doFinal(body)
    }

    private fun wipeLocked() {
        prefs.edit().remove(KEY_WRAPPED_KEYSET).remove(KEY_TIER).apply()
        try {
            if (keyStore.containsAlias(SessionStorageNames.KEY_ALIAS)) {
                keyStore.deleteEntry(SessionStorageNames.KEY_ALIAS)
            }
        } catch (ignored: GeneralSecurityException) {
            // The key is already unusable; a failed delete cannot make it worse.
        }
    }

    private companion object {
        const val ANDROID_KEYSTORE = "AndroidKeyStore"
        const val STRONGBOX_FEATURE = "android.hardware.strongbox_keystore"
        const val CIPHER = "AES/GCM/NoPadding"
        const val KEY_BITS = 256
        const val TAG_BITS = 128
        const val KEY_WRAPPED_KEYSET = "wrapped_keyset"
        const val KEY_TIER = "tier"
    }
}
