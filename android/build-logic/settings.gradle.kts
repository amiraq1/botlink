// build-logic settings.
//
// `includeBuild("..")` is deliberately avoided: pulling the whole Android build
// into build-logic creates a cycle. Instead the root version catalog file is
// read directly, so `libs` is available inside the convention plugins without
// duplicating any version.
dependencyResolutionManagement {
    repositories {
        google()
        mavenCentral()
        gradlePluginPortal()
    }
    versionCatalogs {
        create("libs") {
            from(files("../gradle/libs.versions.toml"))
        }
    }
}

rootProject.name = "build-logic"
