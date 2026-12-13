package com.botlink.android.buildlogic

import com.android.build.api.dsl.ApplicationExtension
import com.android.build.api.dsl.LibraryExtension
import org.gradle.api.Plugin
import org.gradle.api.Project
import org.gradle.kotlin.dsl.dependencies

/**
 * `botlink.android.compose`
 *
 * Enables Compose and adds the BOM plus the tooling artefacts. Modules that draw
 * UI apply this; modules that do not (network, database) never pull Compose in.
 */
class AndroidComposeConventionPlugin : Plugin<Project> {
    override fun apply(target: Project) {
        with(target) {
            pluginManager.apply("org.jetbrains.kotlin.plugin.compose")

            // ApplicationExtension and LibraryExtension expose different
            // BuildFeatures types, so the flag is set on whichever one exists.
            val application = extensions.findByType(ApplicationExtension::class.java)
            if (application != null) {
                application.buildFeatures.compose = true
            } else {
                extensions.getByType(LibraryExtension::class.java).buildFeatures.compose = true
            }

            dependencies {
                val bom = libs.findLibrary("androidx-compose-bom").get()
                add("implementation", platform(bom))
                add("androidTestImplementation", platform(bom))

                add("implementation", libs.findLibrary("androidx-compose-ui").get())
                add("implementation", libs.findLibrary("androidx-compose-ui-graphics").get())
                add("implementation", libs.findLibrary("androidx-compose-ui-tooling-preview").get())
                add("implementation", libs.findLibrary("androidx-compose-material3").get())
                // Status icons (pause, hourglass, check, stop) are not in the
                // core icon set; R8 strips the unused ones from release.
                add("implementation", libs.findLibrary("androidx-compose-material-icons-extended").get())

                // Preview rendering and the layout inspector only need the
                // tooling at debug time, never in a release artifact.
                add("debugImplementation", libs.findLibrary("androidx-compose-ui-tooling").get())
                add("debugImplementation", libs.findLibrary("androidx-compose-ui-test-manifest").get())
                add("androidTestImplementation", libs.findLibrary("androidx-compose-ui-test-junit4").get())
            }
        }
    }
}
