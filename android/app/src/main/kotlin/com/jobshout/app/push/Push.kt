package com.jobshout.app.push

import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.util.Log
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import com.google.firebase.FirebaseApp
import com.google.firebase.FirebaseOptions
import com.google.firebase.messaging.FirebaseMessaging
import com.jobshout.app.BuildConfig
import com.jobshout.app.MainActivity
import com.jobshout.app.R
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlin.coroutines.resume

/**
 * Push notifications through FCM. The server sends data-only messages
 * (title, body, kind and an id) and this builds the notification, so a tap
 * goes to the same place whether the app was open or not.
 */
object Push {
    const val EXTRA_KIND = "push_kind"
    const val EXTRA_ID = "push_id"
    const val KIND_APPROVAL = "approval"
    const val KIND_TASK = "task"

    private const val CHANNEL_APPROVALS = "approvals"
    private const val CHANNEL_TASKS = "tasks"

    /** True once Firebase is set up; false when this build has no FCM config. */
    var enabled = false
        private set

    fun configure(context: Context): Boolean {
        if (listOf(BuildConfig.FCM_APP_ID, BuildConfig.FCM_PROJECT_ID, BuildConfig.FCM_API_KEY, BuildConfig.FCM_SENDER_ID).any { it.isBlank() }) {
            Log.i("JobShout", "push off: no FCM config in this build")
            return false
        }
        val options = FirebaseOptions.Builder()
            .setApplicationId(BuildConfig.FCM_APP_ID)
            .setProjectId(BuildConfig.FCM_PROJECT_ID)
            .setApiKey(BuildConfig.FCM_API_KEY)
            .setGcmSenderId(BuildConfig.FCM_SENDER_ID)
            .build()
        if (FirebaseApp.getApps(context).isEmpty()) FirebaseApp.initializeApp(context, options)
        FirebaseMessaging.getInstance().isAutoInitEnabled = true
        createChannels(context)
        enabled = true
        return true
    }

    /** This install's FCM token, or null if push is off or Firebase can't get one. */
    suspend fun token(): String? {
        if (!enabled) return null
        return suspendCancellableCoroutine { cont ->
            FirebaseMessaging.getInstance().token.addOnCompleteListener { task ->
                if (!task.isSuccessful) Log.w("JobShout", "FCM token failed", task.exception)
                cont.resume(if (task.isSuccessful) task.result else null)
            }
        }
    }

    private fun createChannels(context: Context) {
        val nm = context.getSystemService(NotificationManager::class.java)
        nm.createNotificationChannel(NotificationChannel(CHANNEL_APPROVALS, "Approvals",
            NotificationManager.IMPORTANCE_HIGH).apply { description = "An agent is waiting for your decision" })
        nm.createNotificationChannel(NotificationChannel(CHANNEL_TASKS, "Finished tasks",
            NotificationManager.IMPORTANCE_DEFAULT).apply { description = "A task you started is done" })
    }

    /** What a message asks for, or null if it isn't one of ours. */
    data class Note(val kind: String, val id: String, val title: String, val body: String)

    fun parse(data: Map<String, String>): Note? {
        val kind = data["kind"] ?: return null
        val id = when (kind) {
            KIND_APPROVAL -> data["approval_id"]
            KIND_TASK -> data["task_id"]
            else -> null
        } ?: return null
        return Note(kind, id, data["title"].orEmpty(), data["body"].orEmpty())
    }

    fun show(context: Context, note: Note) {
        val nm = NotificationManagerCompat.from(context)
        if (!nm.areNotificationsEnabled()) return
        val open = Intent(context, MainActivity::class.java)
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_SINGLE_TOP)
            .putExtra(EXTRA_KIND, note.kind)
            .putExtra(EXTRA_ID, note.id)
        val tag = "${note.kind}:${note.id}"
        val tap = PendingIntent.getActivity(context, tag.hashCode(), open,
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
        val n = NotificationCompat.Builder(context, if (note.kind == KIND_APPROVAL) CHANNEL_APPROVALS else CHANNEL_TASKS)
            .setSmallIcon(R.drawable.ic_notification)
            .setContentTitle(note.title)
            .setContentText(note.body)
            .setStyle(NotificationCompat.BigTextStyle().bigText(note.body))
            .setCategory(if (note.kind == KIND_APPROVAL) NotificationCompat.CATEGORY_REMINDER else NotificationCompat.CATEGORY_STATUS)
            .setPriority(if (note.kind == KIND_APPROVAL) NotificationCompat.PRIORITY_HIGH else NotificationCompat.PRIORITY_DEFAULT)
            .setContentIntent(tap)
            .setAutoCancel(true)
            .build()
        try {
            nm.notify(tag, 0, n)
        } catch (e: SecurityException) {
            // Permission revoked between the check and the post.
            Log.w("JobShout", "notification not shown", e)
        }
    }
}
