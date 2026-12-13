// Room-backed cache for group summaries (Phase 3).
plugins {
    id("botlink.android.library")
    id("com.google.devtools.ksp")
}

android {
    // Room needs the schema export location for versioned migrations.
}

dependencies {
    implementation(project(":core:model"))

    api(libs.androidx.room.runtime)
    implementation(libs.androidx.room.ktx)
    ksp(libs.androidx.room.compiler)

    testImplementation(libs.junit)
    testImplementation(libs.kotlinx.coroutines.test)
    testImplementation(libs.robolectric)
    testImplementation(libs.androidx.test.core)
}

ksp {
    arg("room.schemaLocation", "$projectDir/schemas")
}
