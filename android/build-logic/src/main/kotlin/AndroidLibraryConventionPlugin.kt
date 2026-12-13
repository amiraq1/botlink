package com.botlink.android.buildlogic

import com.android.build.api.dsl.LibraryExtension
import org.gradle.api.JavaVersion
import org.gradle.api.Plugin
import org.gradle.api.Project
import org.gradle.kotlin.dsl.configure

/**
 * `botlink.android.library`
 *
 * Base setup for every `core:*` and `feature:*` module. Namespacing follows the
 * module path (`com.botlink.android.core.designsystem`) so a resource or class
 * collision is impossible by construction.
 */
class AndroidLibraryConventionPlugin : Plugin<Project> {
    override fun apply(target: Project) {
        with(target) {
            pluginManager.apply("com.android.library")
            pluginManager.apply("org.jetbrains.kotlin.android")
            pluginManager.apply("botlink.quality")

            extensions.configure<LibraryExtension> {
                compileSdk = BotlinkBuildConfig.COMPILE_SDK
                namespace = BotlinkBuildConfig.namespaceFor(path)

                defaultConfig {
                    minSdk = BotlinkBuildConfig.MIN_SDK
                    testInstrumentationRunner = "androidx.test.runner.AndroidJUnitRunner"
                    // Only modules that actually ship keep rules get a
                    // consumer-rules.pro; an absent file must not break the build.
                    val consumerRules = file("consumer-rules.pro")
                    if (consumerRules.exists()) {
                        consumerProguardFiles(consumerRules)
                    }
                }

                buildFeatures {
                    buildConfig = false
                }

                compileOptions {
                    sourceCompatibility = JavaVersion.VERSION_17
                    targetCompatibility = JavaVersion.VERSION_17
                }

                testOptions {
                    unitTests {
                        isIncludeAndroidResources = true
                        isReturnDefaultValues = true
                    }
                }
            }

            configureKotlin()
        }
    }
}
