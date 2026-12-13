// Network layer: Ktor client, cookie policy, error mapping. No UI, no Android
// framework calls beyond what OkHttp needs, so the header policy is unit-tested
// on the JVM with a mock engine.
plugins {
    id("botlink.android.library")
    id("org.jetbrains.kotlin.plugin.serialization")
}

dependencies {
    // api: the app passes an HttpClient and a Json instance into BotlinkClient,
    // so both types must be visible to its compile classpath.
    api(project(":core:model"))
    api(libs.ktor.client.core)
    api(libs.kotlinx.serialization.json)

    implementation(libs.ktor.client.okhttp)
    implementation(libs.ktor.client.logging)
    implementation(libs.kotlinx.coroutines.android)

    testImplementation(libs.junit)
    testImplementation(libs.kotlinx.coroutines.test)
    testImplementation(libs.ktor.client.mock)
}
