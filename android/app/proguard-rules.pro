# BOTLINK Android — R8 keep rules.
#
# Release builds shrink from day one (isMinifyEnabled = true in the application
# convention plugin), so a missing rule fails in Phase 1 instead of Phase 6.
# The rules below cover the libraries the later phases add: Ktor and
# kotlinx.serialization (Phase 2) and Tink (Phase 2, session storage).

# --- kotlinx.serialization ---------------------------------------------------
-keepattributes *Annotation*, InnerClasses
-dontnote kotlinx.serialization.**
-dontwarn kotlinx.serialization.**

-keepclassmembers class kotlinx.serialization.json.** {
    *** Companion;
}
-keepclasseswithmembers class kotlinx.serialization.json.** {
    kotlinx.serialization.KSerializer serializer(...);
}

# Generated serializers and their companions for every app class.
-keep,includedescriptorclasses class com.botlink.android.**$$serializer { *; }
-keepclassmembers class com.botlink.android.** {
    *** Companion;
}
-keepclasseswithmembers class com.botlink.android.** {
    kotlinx.serialization.KSerializer serializer(...);
}

# --- Ktor -------------------------------------------------------------------
-keep class io.ktor.** { *; }
-keepclassmembers class io.ktor.** { volatile <fields>; }
-dontwarn io.ktor.**
-dontwarn org.slf4j.**
-dontwarn kotlinx.coroutines.**

# --- Tink -------------------------------------------------------------------
-keep class com.google.crypto.tink.** { *; }
-keep class com.google.protobuf.** { *; }
-dontwarn com.google.crypto.tink.**
