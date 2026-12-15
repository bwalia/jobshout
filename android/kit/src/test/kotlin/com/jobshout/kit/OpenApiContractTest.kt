package com.jobshout.kit

import com.jobshout.kit.api.Endpoints
import org.junit.Assert.assertTrue
import org.junit.Test
import org.yaml.snakeyaml.Yaml
import java.io.File

/**
 * The iOS client is generated from server/api/openapi.yaml; this app's calls
 * are hand-written, so this test holds them to the same spec. With the Go
 * route-drift test, the app can't call a route the server doesn't have.
 */
class OpenApiContractTest {
    @Suppress("UNCHECKED_CAST")
    private val paths: Map<String, Map<String, Any>> by lazy {
        val file = File(System.getProperty("openapi.spec") ?: "../../server/api/openapi.yaml")
        val doc = Yaml().load<Map<String, Any>>(file.readText())
        doc["paths"] as Map<String, Map<String, Any>>
    }

    @Test
    fun everyEndpointIsInTheSpec() {
        val missing = Endpoints.all.filter { e ->
            paths[e.path]?.containsKey(e.method.lowercase()) != true
        }
        assertTrue("Not in server/api/openapi.yaml: $missing", missing.isEmpty())
    }

    @Test
    fun publicEndpointsAreUnauthenticatedInTheSpec() {
        // An operation with `security: []` must not carry a token; the reverse
        // (public in the app, secured in the spec) would send calls without one.
        for (e in Endpoints.all.filter { it.public }) {
            @Suppress("UNCHECKED_CAST")
            val op = paths.getValue(e.path).getValue(e.method.lowercase()) as Map<String, Any>
            val security = op["security"] as? List<*>
            assertTrue("${e.method} ${e.path} is public here but secured in the spec", security != null && security.isEmpty())
        }
    }

    @Test
    fun androidIsAnAcceptedDevicePlatform() {
        val spec = File(System.getProperty("openapi.spec") ?: "../../server/api/openapi.yaml").readText()
        assertTrue(spec.contains("enum: [ios, android, macos, watchos]"))
    }

    @Test
    fun pushRequestMatchesTheSpec() {
        val body = com.jobshout.kit.api.JobShoutJson.encodeToString(
            com.jobshout.kit.api.DevicePushRequest.serializer(), com.jobshout.kit.api.DevicePushRequest("t"))
        // encodeDefaults matters: without it the provider is dropped and the server assumes APNs.
        assertTrue("provider missing from $body", body.contains("\"provider\":\"fcm\""))
        val spec = File(System.getProperty("openapi.spec") ?: "../../server/api/openapi.yaml").readText()
        assertTrue(spec.contains("enum: [apns, fcm]"))
    }
}
