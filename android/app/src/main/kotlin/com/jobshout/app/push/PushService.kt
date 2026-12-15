package com.jobshout.app.push

import com.google.firebase.messaging.FirebaseMessagingService
import com.google.firebase.messaging.RemoteMessage
import com.jobshout.app.JobShoutApplication

/** Receives FCM token rotations and messages. */
class PushService : FirebaseMessagingService() {
    override fun onNewToken(token: String) {
        (application as JobShoutApplication).model.pushTokenChanged(token)
    }

    override fun onMessageReceived(message: RemoteMessage) {
        val note = Push.parse(message.data) ?: return
        Push.show(this, note)
        (application as JobShoutApplication).model.notified(note.kind)
    }
}
