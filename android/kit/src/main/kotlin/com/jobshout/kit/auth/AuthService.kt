package com.jobshout.kit.auth

import com.jobshout.kit.api.ApiError
import com.jobshout.kit.api.AuthResponse
import com.jobshout.kit.api.DeviceInfo
import com.jobshout.kit.api.EnabledStatus
import com.jobshout.kit.api.Endpoints
import com.jobshout.kit.api.GoogleCompleteRequest
import com.jobshout.kit.api.HttpCore
import com.jobshout.kit.api.JobShoutJson
import com.jobshout.kit.api.LoginRequest
import com.jobshout.kit.api.RefreshRequest
import com.jobshout.kit.api.RegisterRequest

/** How this install describes itself at sign-in. */
data class DeviceDescriptor(val name: String, val appVersion: String) {
    fun info(knownId: String?) = DeviceInfo(id = knownId, platform = "android", name = name, appVersion = appVersion)
}

/** Sign-in, sign-out and token refresh against the unauthenticated client. */
class AuthService(private val http: HttpCore, private val device: DeviceDescriptor) {

    suspend fun login(email: String, password: String, knownDeviceId: String?): StoredSession =
        post(Endpoints.login, JobShoutJson.encodeToString(LoginRequest.serializer(),
            LoginRequest(email.trim(), password, device.info(knownDeviceId))))

    suspend fun register(email: String, password: String, fullName: String, orgName: String, knownDeviceId: String?): StoredSession =
        post(Endpoints.register, JobShoutJson.encodeToString(RegisterRequest.serializer(),
            RegisterRequest(email.trim(), password, fullName.trim(), orgName.trim(), device.info(knownDeviceId))))

    suspend fun completeGoogle(ticket: String, knownDeviceId: String?): StoredSession =
        post(Endpoints.googleComplete, JobShoutJson.encodeToString(GoogleCompleteRequest.serializer(),
            GoogleCompleteRequest(ticket, device.info(knownDeviceId))))

    /** Throws on failure so the app can log why; callers treat failure as "off". */
    suspend fun googleEnabled(): Boolean =
        http.call(Endpoints.googleStatus, EnabledStatus.serializer())?.enabled ?: false

    suspend fun refresh(refreshToken: String): RefreshOutcome = try {
        RefreshOutcome.Renewed(post(Endpoints.refresh,
            JobShoutJson.encodeToString(RefreshRequest.serializer(), RefreshRequest(refreshToken))))
    } catch (e: ApiError) {
        if (e.status == 401) RefreshOutcome.Rejected else throw e
    }

    /** Revokes this device's session on the server. Best-effort. */
    suspend fun logout(refreshToken: String) {
        runCatching {
            http.call<Unit>(Endpoints.logout, null,
                body = JobShoutJson.encodeToString(RefreshRequest.serializer(), RefreshRequest(refreshToken)))
        }
    }

    private suspend fun post(endpoint: com.jobshout.kit.api.Endpoint, body: String): StoredSession {
        val r = http.call(endpoint, AuthResponse.serializer(), body = body)
            ?: throw ApiError(null, "JobShout didn't return a session.")
        return StoredSession(r.accessToken, r.refreshToken, r.deviceId, r.user.id)
    }
}
