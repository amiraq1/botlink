plugins {
    id("botlink.android.library")
    id("botlink.android.compose")
}

android {
    buildFeatures {
        // Previews and theme code are the only content; no BuildConfig needed.
        buildConfig = false
    }
}

dependencies {
    // GroupStatus appears in the badge's public signature.
    api(project(":core:model"))

    testImplementation(libs.junit)
}
