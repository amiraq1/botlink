package com.botlink.android.buildlogic

import org.gradle.api.Plugin
import org.gradle.api.Project
import org.gradle.kotlin.dsl.dependencies

/**
 * `botlink.android.hilt`
 *
 * Applies Hilt and the KSP processor. Applied only by modules that actually
 * inject — :app, :core:network, :core:datastore, :core:database and the
 * feature modules — so a pure UI module never pays the annotation-processing
 * cost.
 */
class AndroidHiltConventionPlugin : Plugin<Project> {
    override fun apply(target: Project) {
        with(target) {
            pluginManager.apply("com.google.devtools.ksp")
            pluginManager.apply("com.google.dagger.hilt.android")

            dependencies {
                add("implementation", libs.findLibrary("hilt-android").get())
                add("ksp", libs.findLibrary("hilt-compiler").get())
            }
        }
    }
}
