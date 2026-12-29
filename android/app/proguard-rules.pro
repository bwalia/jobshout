# WebRTC is called from native code by name.
-keep class org.webrtc.** { *; }
-keep class org.jni_zero.** { *; }
# Named by the library but not in it, nor used.
-dontwarn org.jni_zero.JniZeroJni
# kotlinx.serialization: keep generated serializers for the kit's wire types.
-keepattributes *Annotation*, InnerClasses
-keepclassmembers class com.jobshout.kit.** {
    *** Companion;
    kotlinx.serialization.KSerializer serializer(...);
}
-keep,includedescriptorclasses class com.jobshout.kit.**$$serializer { *; }
-dontwarn org.conscrypt.**
-dontwarn org.bouncycastle.**
-dontwarn org.openjsse.**
