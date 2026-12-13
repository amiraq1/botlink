# R8 rules for :core:datastore, applied to any app that depends on it.
#
# The session payload is a kotlinx.serialization class, and the keyset is read by
# Tink. R8 sees neither through reflection, so both need explicit keeps.

-keepattributes *Annotation*, InnerClasses
-dontnote kotlinx.serialization.**

# Serializers generated for this module's classes.
-keep,includedescriptorclasses class com.botlink.android.core.datastore.**$$serializer { *; }
-keepclassmembers class com.botlink.android.core.datastore.** {
    *** Companion;
}
-keepclasseswithmembers class com.botlink.android.core.datastore.** {
    kotlinx.serialization.KSerializer serializer(...);
}

# Tink reads its keyset through protobuf-lite and reflection on key managers.
-keep class com.google.crypto.tink.** { *; }
-keepclassmembers class com.google.crypto.tink.** { *; }
-dontwarn com.google.crypto.tink.**
-keep class com.google.crypto.tink.shaded.protobuf.** { *; }
-dontwarn com.google.crypto.tink.shaded.protobuf.**
-dontwarn javax.annotation.**
