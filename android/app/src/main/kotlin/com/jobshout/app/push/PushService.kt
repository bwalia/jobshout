package com.jobshout.app.push

import com.google.firebase.messaging.FirebaseMessagingService
import com.google.firebase.messaging.RemoteMessage
import com.jobshout.app.JobShoutApplication
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.runBlocking

/** Receives FCM token rotations and messages. */
class PushService : FirebaseMessagingService() {
    override fun onNewToken(token: String) {
        (application as JobShoutApplication).model.pushTokenChanged(token)
    }

    override fun onMessageReceived(message: RemoteMessage) {
        val app = application as JobShoutApplication
        val call = message.data["call"]
        if (call != null) {
            val name = message.data["name"].orEmpty()
            // The phone's rules run on the main thread. This one waits, as Android
            // lets the app start ringing only until this returns.
            runBlocking(Dispatchers.Main) {
                when (message.data["kind"]) {
                    Push.KIND_CALL -> app.calls.pushed(call, name, message.data["ai"] == "true")
                    Push.KIND_MISSED, Push.KIND_CALL_OVER -> app.calls.over(call)
                }
            }
        }
        val note = Push.parse(message.data) ?: return
        Push.show(this, note)
        app.model.notified(note.kind)
    }
}
