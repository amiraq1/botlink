package com.botlink.android.core.datastore.session

import org.junit.Assert.assertEquals
import org.junit.Test

class KeyTierPolicyTest {
    @Test
    fun `API 26 and 27 never ask for StrongBox`() {
        assertEquals(listOf(KeyTier.Tee), KeyTierPolicy.candidates(26, strongBoxFeature = true))
        assertEquals(listOf(KeyTier.Tee), KeyTierPolicy.candidates(27, strongBoxFeature = true))
    }

    @Test
    fun `API 28 without the feature flag stays on TEE`() {
        assertEquals(listOf(KeyTier.Tee), KeyTierPolicy.candidates(28, strongBoxFeature = false))
        assertEquals(listOf(KeyTier.Tee), KeyTierPolicy.candidates(35, strongBoxFeature = false))
    }

    @Test
    fun `API 28 with the feature flag tries StrongBox then falls back to TEE`() {
        assertEquals(
            listOf(KeyTier.StrongBox, KeyTier.Tee),
            KeyTierPolicy.candidates(28, strongBoxFeature = true)
        )
        assertEquals(
            listOf(KeyTier.StrongBox, KeyTier.Tee),
            KeyTierPolicy.candidates(35, strongBoxFeature = true)
        )
    }

    @Test
    fun `TEE is always the last resort`() {
        for (sdk in 26..35) {
            val tiers = KeyTierPolicy.candidates(sdk, strongBoxFeature = true)
            assertEquals(KeyTier.Tee, tiers.last())
        }
    }
}
