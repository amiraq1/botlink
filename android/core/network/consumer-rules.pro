# R8 rules for :core:network, applied to any app that depends on it.
#
# Ktor resolves engines, plugins and content converters by name, and
# kotlinx.serialization resolves generated serializers by reflection on the
# companion. Without these keeps, release builds fail at runtime on the first
# request while debug builds pass.

-keepattributes *Annotation*, InnerClasses, Signature, RuntimeVisibleAnnotations

# --- kotlinx.serialization ---------------------------------------------------
-dontnote kotlinx.serialization.**
-dontwarn kotlinx.serialization.**

-keepclassmembers class kotlinx.serialization.json.** {
    *** Companion;
}
-keepclasseswithmembers class kotlinx.serialization.json.** {
    kotlinx.serialization.KSerializer serializer(...);
}
-keep,includedescriptorclasses class com.botlink.android.core.network.**$$serializer { *; }
-keepclassmembers class com.botlink.android.core.network.** {
    *** Companion;
}
-keepclasseswithmembers class com.botlink.android.core.network.** {
    kotlinx.serialization.KSerializer serializer(...);
}

# --- Ktor --------------------------------------------------------------------
-keep class io.ktor.** { *; }
-keepclassmembers class io.ktor.** { volatile <fields>; }
-dontwarn io.ktor.**
-dontwarn org.slf4j.**
-dontwarn kotlinx.coroutines.debug.**

# Ktor 3 resolves engines through ServiceLoader.
-keep class io.ktor.client.engine.** { *; }
-keep class io.ktor.serialization.kotlinx.** { *; }
-keepnames class io.ktor.client.engine.okhttp.OkHttp

# OkHttp reflects on its own builders and platform classes.
-dontwarn okhttp3.**
-dontwarn okio.**
-dontwarn org.conscrypt.**
-dontwarn org.bouncycastle.**
-dontwarn org.openjsse.**
