// BOTLINK Android — Gradle settings.
//
// Module graph is declared up front even where a module is still a stub, so
// the dependency direction is fixed early: feature -> core, never the reverse.
pluginManagement {
    // build-logic is a composite build, not a subproject: its convention
    // plugins must compile before any module build script is evaluated.
    // `include(":build-logic")` would put it in the same build, where a
    // sibling project's plugins cannot be applied.
    includeBuild("build-logic")
    repositories {
        google {
            content {
                includeGroupByRegex("com\\.android.*")
                includeGroupByRegex("com\\.google.*")
                includeGroupByRegex("androidx.*")
            }
        }
        mavenCentral()
        gradlePluginPortal()
    }
}

dependencyResolutionManagement {
    repositoriesMode.set(RepositoriesMode.FAIL_ON_PROJECT_REPOS)
    repositories {
        google()
        mavenCentral()
    }
}

rootProject.name = "botlink-android"

// --- app -------------------------------------------------------------------
include(":app")

// --- core ------------------------------------------------------------------
include(":core:designsystem")
include(":core:model")
include(":core:network")
include(":core:datastore")
include(":core:database")

// --- features --------------------------------------------------------------
include(":feature:auth")
include(":feature:groups")
include(":feature:groupchat")
include(":feature:settings")
