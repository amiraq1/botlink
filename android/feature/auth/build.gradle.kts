// Login screen, ViewModel and the repository that turns a password into a
// stored session. UI only: the header policy lives in :core:network.
plugins {
    id("botlink.android.library")
    id("botlink.android.compose")
}

dependencies {
    implementation(project(":core:designsystem"))
    implementation(project(":core:network"))
    implementation(project(":core:datastore"))

    implementation(libs.androidx.lifecycle.viewmodel.compose)
    implementation(libs.androidx.lifecycle.runtime.compose)
    implementation(libs.kotlinx.coroutines.android)

    testImplementation(libs.junit)
    testImplementation(libs.kotlinx.coroutines.test)
}
