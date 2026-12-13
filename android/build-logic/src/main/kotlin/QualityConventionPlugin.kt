package com.botlink.android.buildlogic

import io.gitlab.arturbosch.detekt.Detekt
import io.gitlab.arturbosch.detekt.DetektCreateBaselineTask
import io.gitlab.arturbosch.detekt.extensions.DetektExtension
import org.gradle.api.Plugin
import org.gradle.api.Project
import org.gradle.kotlin.dsl.configure
import org.gradle.kotlin.dsl.withType

/**
 * `botlink.quality`
 *
 * The gate that every module inherits. Two rules matter:
 *
 *  1. ktlint and detekt are applied here, not per module, so a new module is
 *     checked without anyone remembering to wire it.
 *  2. Both fail the build on any finding. `ignoreFailures = false` plus
 *     `warningsAsErrors` means a warning is a build break, which is the only
 *     way a style rule survives contact with a deadline.
 *
 * `./gradlew check` therefore runs: unit tests, ktlint, detekt.
 */
class QualityConventionPlugin : Plugin<Project> {
    override fun apply(target: Project) {
        with(target) {
            pluginManager.apply("org.jlleitschuh.gradle.ktlint")
            pluginManager.apply("io.gitlab.arturbosch.detekt")

            // --- ktlint ---------------------------------------------------
            extensions.configure<org.jlleitschuh.gradle.ktlint.KtlintExtension> {
                version.set(libs.findVersion("ktlint").get().requiredVersion)
                // Android generates sources (R, BuildConfig, Room); linting
                // them produces noise nobody can act on.
                filter {
                    exclude { it.file.path.contains("/build/") }
                    exclude { it.file.path.contains("/generated/") }
                }
                disabledRules.set(
                    setOf(
                        // Compose function names are PascalCase by convention,
                        // which the standard function-naming rule rejects.
                        "standard:function-naming",
                    ),
                )
            }

            // --- detekt ---------------------------------------------------
            extensions.configure<DetektExtension> {
                buildUponDefaultConfig = true
                allRules = false
                config.setFrom(files(rootProject.file("config/detekt/detekt.yml")))
                baseline = file("detekt-baseline.xml")
                parallel = true
                ignoreFailures = false
            }

            tasks.withType<Detekt>().configureEach {
                jvmTarget = BotlinkBuildConfig.JVM_TARGET
                // Surface findings in the PR diff rather than only in the log.
                reports {
                    html.required.set(true)
                    xml.required.set(true)
                    sarif.required.set(true)
                    txt.required.set(false)
                    md.required.set(false)
                }
                exclude("**/build/**")
                exclude("**/generated/**")
            }

            tasks.withType<DetektCreateBaselineTask>().configureEach {
                jvmTarget = BotlinkBuildConfig.JVM_TARGET
            }

            // `check` is what CI runs; make the intent explicit.
            tasks.named("check") {
                dependsOn("ktlintCheck", "detekt")
            }
        }
    }
}
