package com.jobshout.app.calls

import android.Manifest
import android.app.KeyguardManager
import android.content.Context
import android.content.Intent
import android.os.Bundle
import android.view.WindowManager
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import com.jobshout.app.JobShoutApplication
import com.jobshout.app.ui.screens.InCall
import com.jobshout.app.ui.theme.JobShoutTheme

/**
 * The call, full screen and over the lock screen. It shows the call and nothing
 * else of JobShout, so the phone stays locked.
 */
class CallActivity : ComponentActivity() {
    private val calls get() = (application as JobShoutApplication).calls

    // Refused, accept() rejects the call and says why.
    private val microphone = registerForActivityResult(ActivityResultContracts.RequestPermission()) { calls.accept() }

    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        setShowWhenLocked(true)
        setTurnScreenOn(true)
        window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        if (savedInstanceState == null) handle(intent)
        setContent {
            JobShoutTheme {
                val call by calls.call.collectAsState()
                LaunchedEffect(call == null) { if (call == null) finish() }
                call?.let { InCall(it, calls, ::answer) }
            }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        handle(intent)
    }

    private fun handle(intent: Intent?) {
        if (intent?.getBooleanExtra(EXTRA_ANSWER, false) != true) return
        intent.removeExtra(EXTRA_ANSWER)
        answer()
    }

    private fun answer() {
        if ((application as JobShoutApplication).media.microphone()) return calls.accept()
        // The question cannot be shown over the lock screen.
        val lock = getSystemService(KeyguardManager::class.java)
        if (!lock.isKeyguardLocked) return microphone.launch(Manifest.permission.RECORD_AUDIO)
        lock.requestDismissKeyguard(this, object : KeyguardManager.KeyguardDismissCallback() {
            override fun onDismissSucceeded() = microphone.launch(Manifest.permission.RECORD_AUDIO)
        })
    }

    companion object {
        private const val EXTRA_ANSWER = "answer"

        fun intent(context: Context, answer: Boolean = false): Intent = Intent(context, CallActivity::class.java)
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_SINGLE_TOP)
            .putExtra(EXTRA_ANSWER, answer)
    }
}
