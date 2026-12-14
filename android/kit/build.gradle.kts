plugins {
    alias(libs.plugins.kotlin.jvm)
    alias(libs.plugins.kotlin.serialization)
}

// Plain JVM: everything that isn't UI or Android storage lives here, so its
// tests run with `./gradlew :kit:test`, no emulator (like JobShoutKit on macOS).
kotlin { jvmToolchain(17) }

dependencies {
    api(libs.coroutines.core)
    api(libs.serialization.json)
    api(libs.okhttp)

    testImplementation(libs.junit)
    testImplementation(libs.coroutines.test)
    testImplementation(libs.okhttp.mockwebserver)
    testImplementation(libs.snakeyaml)
}

// The contract test reads the same spec the iOS client is generated from.
tasks.test {
    systemProperty("openapi.spec", rootProject.file("../server/api/openapi.yaml").absolutePath)
}
