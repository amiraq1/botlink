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

        // The server the app talks to. `-Pbotlink.baseUrl=https://…` overrides it;
        // the default is the emulator's host loopback, which is debug-only.
        val baseUrl = providers.gradleProperty("botlink.baseUrl").getOrElse("http://10.0.2.2:8080")
        buildConfigField("String", "BASE_URL", "\"$baseUrl\"")
    }

    buildTypes {
        debug {
            // Header logging is sanitised but still debug-only.
            buildConfigField("boolean", "LOG_HEADERS", "true")
        }
        release {
            buildConfigField("boolean", "LOG_HEADERS", "false")
        }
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
    implementation(project(":core:network"))
    implementation(project(":core:datastore"))
    implementation(project(":core:database"))
    implementation(project(":feature:auth"))
    implementation(project(":feature:groups"))

    implementation(libs.androidx.core.ktx)
    implementation(libs.androidx.activity.compose)
    implementation(libs.androidx.lifecycle.runtime.ktx)
    implementation(libs.androidx.lifecycle.runtime.compose)
    implementation(libs.androidx.lifecycle.viewmodel.compose)
    implementation(libs.androidx.navigation.compose)
    implementation(libs.kotlinx.coroutines.android)

    testImplementation(libs.junit)
}
