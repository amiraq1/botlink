package com.botlink.android.core.datastore.session

/** Which Keymaster backs the Keystore key that wraps the Tink keyset. */
enum class KeyTier(val label: String) {
    StrongBox("strongbox"),
    Tee("tee"),
    Software("software")
}

/**
 * The key tiers to try, in order.
 *
 * StrongBox Keymaster starts at API 28, not 26, and even on 28+ some devices do
 * not ship it — so the package-manager feature flag decides, not the API level
 * alone. Pure input, no Android classes, so a JVM test can prove that API 26/27
 * never asks for StrongBox.
 */
object KeyTierPolicy {
    const val STRONGBOX_MIN_SDK = 28

    fun candidates(sdkInt: Int, strongBoxFeature: Boolean): List<KeyTier> =
        if (sdkInt >= STRONGBOX_MIN_SDK && strongBoxFeature) {
            listOf(KeyTier.StrongBox, KeyTier.Tee)
        } else {
            listOf(KeyTier.Tee)
        }
}
