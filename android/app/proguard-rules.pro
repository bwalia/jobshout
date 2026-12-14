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
