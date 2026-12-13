// Encrypted session storage: the token blob lives in DataStore, the data key is
// a Tink AEAD keyset wrapped by an Android Keystore key, and the keyset itself
// sits in a SharedPreferences file so both paths are named in the backup rules.
plugins {
    id("botlink.android.library")
    id("org.jetbrains.kotlin.plugin.serialization")
}

dependencies {
    implementation(libs.androidx.datastore.preferences)
    implementation(libs.tink.android)
    implementation(libs.kotlinx.serialization.json)
    implementation(libs.kotlinx.coroutines.android)

    testImplementation(libs.junit)
    testImplementation(libs.kotlinx.coroutines.test)
}
