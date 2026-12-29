package com.jobshout.app

import android.content.Intent
import android.os.Bundle
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.fragment.app.FragmentActivity
import com.jobshout.app.platform.GoogleSignIn
import com.jobshout.app.push.Push
import com.jobshout.app.ui.JobShoutRoot
import com.jobshout.app.ui.theme.JobShoutTheme
import kotlinx.coroutines.flow.MutableStateFlow

// FragmentActivity (not ComponentActivity) so BiometricPrompt can attach.
class MainActivity : FragmentActivity() {
    /** The last Google callback, consumed by the sign-in screen. */
    val googleCallback = MutableStateFlow<GoogleSignIn.Outcome?>(null)

    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        if (savedInstanceState == null) handle(intent)
        val model = (application as JobShoutApplication).model
        setContent { JobShoutTheme { JobShoutRoot(model, this) } }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        handle(intent)
    }

    private fun handle(intent: Intent?) {
        val uri = intent?.data
        if (GoogleSignIn.isCallback(uri)) googleCallback.value = GoogleSignIn.outcome(uri!!)
        openNotification(intent)
    }

    /** A notification tap: Approvals for an approval, the task for a finished task. */
    private fun openNotification(intent: Intent?) {
        val kind = intent?.getStringExtra(Push.EXTRA_KIND) ?: return
        val id = intent.getStringExtra(Push.EXTRA_ID)
        // Handled once: a rotation re-delivers the same intent to onCreate.
        intent.removeExtra(Push.EXTRA_KIND)
        val model = (application as JobShoutApplication).model
        when (kind) {
            Push.KIND_APPROVAL -> model.openApprovals()
            Push.KIND_MISSED -> model.openPhone()
            Push.KIND_TASK -> if (id != null) model.openTask(id)
        }
    }
}
