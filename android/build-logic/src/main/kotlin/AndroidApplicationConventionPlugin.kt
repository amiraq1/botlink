package com.botlink.android.buildlogic

import com.android.build.api.dsl.ApplicationExtension
import org.gradle.api.JavaVersion
import org.gradle.api.Plugin
import org.gradle.api.Project
import org.gradle.kotlin.dsl.configure

/**
 * `botlink.android.application`
 *
 * Configures :app. Keeps the applicationId, SDK levels and Kotlin alignment in
 * one place so the app module's build file only lists its own concerns.
 */
class AndroidApplicationConventionPlugin : Plugin<Project> {
    override fun apply(target: Project) {
        with(target) {
            pluginManager.apply("com.android.application")
            pluginManager.apply("org.jetbrains.kotlin.android")
            pluginManager.apply("botlink.quality")

            extensions.configure<ApplicationExtension> {
                compileSdk = BotlinkBuildConfig.COMPILE_SDK
                namespace = BotlinkBuildConfig.namespaceFor(path)

                defaultConfig {
                    minSdk = BotlinkBuildConfig.MIN_SDK
                    targetSdk = BotlinkBuildConfig.TARGET_SDK
                    testInstrumentationRunner = "androidx.test.runner.AndroidJUnitRunner"
                }

                buildFeatures {
                    buildConfig = true
                }

                compileOptions {
                    sourceCompatibility = JavaVersion.VERSION_17
                    targetCompatibility = JavaVersion.VERSION_17
                }

                // Keep the release build shrunk from day one: a missing R8 rule
                // is far cheaper to find in Phase 1 than in Phase 6.
                buildTypes {
                    release {
                        isMinifyEnabled = true
                        isShrinkResources = true
                        proguardFiles(
                            getDefaultProguardFile("proguard-android-optimize.txt"),
                            "proguard-rules.pro",
                        )
                    }
                    debug {
                        isMinifyEnabled = false
                    }
                }
            }

            configureKotlin()
        }
    }
}
