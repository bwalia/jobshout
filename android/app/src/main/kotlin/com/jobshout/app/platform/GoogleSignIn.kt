package com.jobshout.app.platform

import android.content.Context
import android.net.Uri
import androidx.browser.customtabs.CustomTabsIntent

/**
 * Opens Google OAuth in a Custom Tab. The server (called with `native=1`)
 * finishes at `jobshout://auth/google?ticket=…`, which MainActivity receives
 * and hands to [outcome].
 */
object GoogleSignIn {
    sealed interface Outcome {
        data class Ticket(val ticket: String) : Outcome
        data class Failed(val message: String) : Outcome
    }

    fun open(context: Context, startUrl: String) {
        CustomTabsIntent.Builder().setShowTitle(true).build().launchUrl(context, Uri.parse(startUrl))
    }

    fun isCallback(uri: Uri?) = uri?.scheme == "jobshout" && uri.host == "auth" && uri.path == "/google"

    fun outcome(uri: Uri): Outcome {
        uri.getQueryParameter("error")?.takeIf { it.isNotEmpty() }?.let {
            return Outcome.Failed(when (it) {
                "denied" -> "Google sign-in was cancelled."
                "missing_code" -> "Google didn't finish authorizing."
                else -> "Google sign-in failed ($it)."
            })
        }
        val ticket = uri.getQueryParameter("ticket")?.takeIf { it.isNotEmpty() }
            ?: return Outcome.Failed("Google didn't return a sign-in ticket.")
        return Outcome.Ticket(ticket)
    }
}
