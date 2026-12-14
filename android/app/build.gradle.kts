plugins {
    alias(libs.plugins.android.application)
    alias(libs.plugins.kotlin.compose)
}

// Ring per build type, like the iOS configurations: Debug → int,
// Staging → acc, Release → prod. Debug can point at a local server with
// `./gradlew installDebug -Pjobshout.env=local [-Pjobshout.localHost=10.0.2.2:8190]`.
val debugEnv = (findProperty("jobshout.env") as String?) ?: "int"
val localHost = (findProperty("jobshout.localHost") as String?) ?: "10.0.2.2:8190"

android {
    namespace = "com.jobshout.app"
    // Compose 1.13 (BOM 2026.12) needs the 37.1 platform; AGP fetches it if missing.
    compileSdk {
        version = release(37) { minorApiLevel = 1 }
    }

    defaultConfig {
        applicationId = "com.jobshout.app"
        minSdk = 28
        targetSdk = 36
        versionCode = 1
        versionName = "0.1.0"
        buildConfigField("String", "JOBSHOUT_LOCAL_HOST", "\"$localHost\"")
        testInstrumentationRunner = "androidx.test.runner.AndroidJUnitRunner"
    }

    buildTypes {
        debug {
            applicationIdSuffix = ".dev"
            versionNameSuffix = "-dev"
            buildConfigField("String", "JOBSHOUT_ENVIRONMENT", "\"$debugEnv\"")
            resValue("string", "app_name", "JobShout Dev")
        }
        create("staging") {
            initWith(getByName("release"))
            applicationIdSuffix = ".staging"
            versionNameSuffix = "-staging"
            // Locally signed with the debug key; CI/Play signing comes with the store work.
            signingConfig = signingConfigs.getByName("debug")
            matchingFallbacks += "release"
            buildConfigField("String", "JOBSHOUT_ENVIRONMENT", "\"acc\"")
            resValue("string", "app_name", "JobShout Staging")
        }
        release {
            isMinifyEnabled = true
            isShrinkResources = true
            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"), "proguard-rules.pro")
            buildConfigField("String", "JOBSHOUT_ENVIRONMENT", "\"prod\"")
            resValue("string", "app_name", "JobShout")
        }
    }

    buildFeatures {
        compose = true
        buildConfig = true
        resValues = true
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
}

kotlin { jvmToolchain(17) }

dependencies {
    implementation(project(":kit"))
    implementation(libs.coroutines.android)

    implementation(platform(libs.compose.bom))
    implementation(libs.compose.ui)
    implementation(libs.compose.ui.tooling.preview)
    implementation(libs.compose.material3)
    implementation(libs.compose.material.icons)
    implementation(libs.activity.compose)
    implementation(libs.lifecycle.runtime.compose)
    implementation(libs.lifecycle.process)
    implementation(libs.navigation.compose)
    implementation(libs.biometric)
    implementation(libs.browser)
    debugImplementation(libs.compose.ui.tooling)

    testImplementation(libs.junit)
}
