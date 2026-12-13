// Pure JVM: domain types must compile and test without the Android framework.
plugins {
    id("botlink.jvm.library")
}

dependencies {
    testImplementation(libs.junit)
}
