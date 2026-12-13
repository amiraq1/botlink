package com.botlink.android.buildlogic

import org.gradle.api.Project
import org.gradle.api.artifacts.VersionCatalog
import org.gradle.api.artifacts.VersionCatalogsExtension
import org.gradle.kotlin.dsl.getByType

/**
 * Access to the root version catalog from convention plugins.
 *
 * build-logic/settings.gradle.kts creates a catalog named `libs` from the root
 * gradle/libs.versions.toml, so this resolves to the same versions the modules
 * use. Without this accessor the plugin sources have no `libs` symbol.
 */
internal val Project.libs: VersionCatalog
    get() = extensions.getByType<VersionCatalogsExtension>().named("libs")
