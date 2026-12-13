// build-logic — convention plugins shared by every module.
//
// Included as a composite build from settings.gradle.kts, so it is compiled
// once and reused. The plugins below are what a module applies; they wire the
// Android/Kotlin/Compose/Hilt setup and, critically, the quality gates, so a
// new module is checked by ktlint and detekt without anyone remembering.
plugins {
    `kotlin-dsl`
}

group = "com.botlink.android.buildlogic"

java {
    sourceCompatibility = JavaVersion.VERSION_17
    targetCompatibility = JavaVersion.VERSION_17
}

kotlin {
    compilerOptions {
        jvmTarget.set(org.jetbrains.kotlin.gradle.dsl.JvmTarget.JVM_17)
    }
}

dependencies {
    compileOnly(libs.android.gradlePlugin)
    compileOnly(libs.kotlin.gradlePlugin)
    compileOnly(libs.compose.gradlePlugin)
    compileOnly(libs.ksp.gradlePlugin)
    compileOnly(libs.hilt.gradlePlugin)

    implementation(libs.ktlint.gradlePlugin)
    implementation(libs.detekt.gradlePlugin)
}

// The version catalog is not automatically visible to convention plugins in a
// composite build; expose it explicitly so `libs.*` resolves in the precompiled
// script sources.
gradlePlugin {
    plugins {
        register("botlinkAndroidApplication") {
            id = "botlink.android.application"
            implementationClass = "com.botlink.android.buildlogic.AndroidApplicationConventionPlugin"
        }
        register("botlinkAndroidLibrary") {
            id = "botlink.android.library"
            implementationClass = "com.botlink.android.buildlogic.AndroidLibraryConventionPlugin"
        }
        register("botlinkAndroidCompose") {
            id = "botlink.android.compose"
            implementationClass = "com.botlink.android.buildlogic.AndroidComposeConventionPlugin"
        }
        register("botlinkAndroidHilt") {
            id = "botlink.android.hilt"
            implementationClass = "com.botlink.android.buildlogic.AndroidHiltConventionPlugin"
        }
        register("botlinkJvmLibrary") {
            id = "botlink.jvm.library"
            implementationClass = "com.botlink.android.buildlogic.JvmLibraryConventionPlugin"
        }
        register("botlinkQuality") {
            id = "botlink.quality"
            implementationClass = "com.botlink.android.buildlogic.QualityConventionPlugin"
        }
    }
}
