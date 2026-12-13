plugins {
    id("botlink.android.application")
    id("botlink.android.compose")
}

android {
    // Overrides the path-derived namespace from the convention plugin: the app
    // owns the root package.
    namespace = "com.botlink.android"

    defaultConfig {
        applicationId = "com.botlink.android"
        versionCode = 1
        versionName = "0.1.0"
    }

    packaging {
        resources {
            excludes += "/META-INF/{AL2.0,LGPL2.1}"
        }
    }
}

dependencies {
    implementation(project(":core:designsystem"))
    implementation(project(":core:model"))

    implementation(libs.androidx.core.ktx)
    implementation(libs.androidx.activity.compose)
    implementation(libs.androidx.lifecycle.runtime.ktx)
    implementation(libs.androidx.lifecycle.runtime.compose)

    testImplementation(libs.junit)
}
