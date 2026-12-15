package com.jobshout.kit.api

import java.io.IOException
import java.net.ConnectException
import java.net.SocketException
import java.net.SocketTimeoutException
import java.net.UnknownHostException
import javax.net.ssl.SSLException
import kotlinx.serialization.SerializationException

/** What a screen shows when a call fails. Same copy as the iOS app. */
class ApiError(val status: Int?, override val message: String) : Exception(message) {
    val isUnauthorized get() = status == 401

    companion object {
        fun forStatus(status: Int, serverMessage: String?): ApiError {
            serverMessage?.takeIf { it.isNotBlank() }?.let { return ApiError(status, it) }
            return when (status) {
                401 -> ApiError(401, "Your session has ended. Sign in again.")
                403 -> ApiError(403, "You don't have permission to do that.")
                404 -> ApiError(404, "That no longer exists.")
                in 500..599 -> ApiError(status, "JobShout had a problem ($status). Try again shortly.")
                else -> ApiError(status, "Request failed ($status).")
            }
        }

        /** Maps anything a call throws to something presentable. */
        fun from(t: Throwable): ApiError = when (t) {
            is ApiError -> t
            is UnknownHostException -> ApiError(null, "You're offline.")
            is SocketTimeoutException -> ApiError(null, "JobShout took too long to answer.")
            is SSLException -> ApiError(null, "Couldn't establish a secure connection to JobShout.")
            is SerializationException -> ApiError(null, "JobShout sent a response this version of the app can't read.")
            is ConnectException -> ApiError(null, "Couldn't reach JobShout. Check your connection and try again.")
            // Reset or aborted mid-response, e.g. the network dropped during a chat reply.
            is SocketException -> ApiError(null, "The connection to JobShout was lost. Try again.")
            // Raw socket text ("Software caused connection abort") means nothing to a user.
            is IOException -> ApiError(null, "Couldn't reach JobShout. Check your connection and try again.")
            else -> ApiError(null, t.message ?: "Something went wrong.")
        }
    }
}
