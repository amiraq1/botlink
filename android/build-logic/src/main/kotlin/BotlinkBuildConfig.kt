package com.botlink.android.buildlogic

import org.gradle.api.JavaVersion
import org.gradle.api.Project
import org.gradle.api.plugins.JavaPluginExtension
import org.gradle.kotlin.dsl.configure
import org.gradle.kotlin.dsl.getByType
import org.gradle.kotlin.dsl.withType
import org.jetbrains.kotlin.gradle.dsl.JvmTarget
import org.jetbrains.kotlin.gradle.dsl.KotlinAndroidProjectExtension
import org.jetbrains.kotlin.gradle.dsl.KotlinJvmProjectExtension
import org.jetbrains.kotlin.gradle.tasks.KotlinCompile

/**
 * Shared configuration applied by every convention plugin.
 *
 * Everything here is a build-hygiene decision that must not drift between
 * modules: the JVM target, the SDK levels, the Kotlin compiler flags and the
 * resource/R class behaviour.
 */
internal object BotlinkBuildConfig {
    const val JVM_TARGET = "17"
    const val MIN_SDK = 26
    const val TARGET_SDK = 35
    const val COMPILE_SDK = 35

    /**
     * Android namespace derived from the Gradle path, so two modules cannot
     * collide and a new module needs no namespace line: `:core:network` becomes
     * `com.botlink.android.core.network`.
     */
    fun namespaceFor(projectPath: String): String {
        val suffix = projectPath.removePrefix(":").replace(':', '.').replace('-', '_')
        return if (suffix.isEmpty()) "com.botlink.android" else "com.botlink.android.$suffix"
    }

    /** Kotlin compiler options shared by every module. */
    val KOTLIN_FREE_COMPILER_ARGS =
        listOf(
            // Explicit API mode is too heavy for UI code; opt-in strictness is
            // limited to warnings-as-errors on the checks that catch real bugs.
            "-Xjvm-default=all",
        )
}

/** Java + Kotlin target alignment, applied to both Android and JVM modules. */
internal fun Project.configureKotlin() {
    extensions.configure<JavaPluginExtension> {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    // Configure the compile tasks, not a specific extension: one rule then
    // covers Android and JVM modules alike, and it does not depend on the
    // Kotlin extension hierarchy (the top-level interface exposes no options).
    tasks.withType<KotlinCompile>().configureEach {
        compilerOptions {
            jvmTarget.set(JvmTarget.JVM_17)
            freeCompilerArgs.addAll(BotlinkBuildConfig.KOTLIN_FREE_COMPILER_ARGS)
            // Warnings are not errors globally (Compose emits many benign ones).
            allWarningsAsErrors.set(false)
        }
    }
}

/** Convenience accessors used by the convention plugins. */
internal val Project.kotlinAndroid: KotlinAndroidProjectExtension
    get() = extensions.getByType()

internal val Project.kotlinJvm: KotlinJvmProjectExtension
    get() = extensions.getByType()
