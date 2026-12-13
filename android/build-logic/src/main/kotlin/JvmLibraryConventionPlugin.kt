package com.botlink.android.buildlogic

import org.gradle.api.Plugin
import org.gradle.api.Project

/**
 * `botlink.jvm.library`
 *
 * For modules that must not touch the Android framework at all. :core:model
 * uses this, which is what makes it testable on a plain JVM and keeps domain
 * types free of `android.*` imports.
 */
class JvmLibraryConventionPlugin : Plugin<Project> {
    override fun apply(target: Project) {
        with(target) {
            pluginManager.apply("org.jetbrains.kotlin.jvm")
            pluginManager.apply("botlink.quality")
            configureKotlin()
        }
    }
}
