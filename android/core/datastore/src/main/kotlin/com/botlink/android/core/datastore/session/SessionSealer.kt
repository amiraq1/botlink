package com.botlink.android.core.datastore.session

/**
 * Seals and opens the session blob.
 *
 * An interface, not a concrete Tink call, so [SessionStore] is testable on the
 * JVM with a plain AES-GCM key: no Keystore, no Android runtime.
 */
interface SessionSealer {
    fun seal(plaintext: ByteArray): ByteArray

    fun open(ciphertext: ByteArray): ByteArray
}

/**
 * Binds the ciphertext to its purpose: a blob sealed for the session cannot be
 * replayed as another record that uses the same keyset.
 */
internal val SESSION_AAD: ByteArray = "botlink-session-v1".toByteArray(Charsets.UTF_8)
