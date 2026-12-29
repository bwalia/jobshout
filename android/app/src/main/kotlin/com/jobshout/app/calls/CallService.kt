package com.jobshout.app.calls

import android.Manifest
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.content.pm.ServiceInfo
import android.media.AudioAttributes
import android.media.AudioManager
import android.media.Ringtone
import android.media.RingtoneManager
import android.media.ToneGenerator
import android.os.Build
import android.os.IBinder
import android.os.PowerManager
import android.os.VibrationEffect
import android.os.Vibrator
import android.util.Log
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import androidx.core.app.Person
import androidx.core.app.ServiceCompat
import androidx.core.content.ContextCompat
import androidx.lifecycle.ProcessLifecycleOwner
import androidx.lifecycle.lifecycleScope
import com.jobshout.app.JobShoutApplication
import com.jobshout.app.R
import com.jobshout.kit.calls.CallCenter.Call
import com.jobshout.kit.calls.CallCenter.Phase
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch

/**
 * A call outside the app: it rings, shows the call over the lock screen and in
 * the notifications, and keeps the app alive while people talk. It starts with
 * a call and stops itself when that ends.
 */
class CallService : Service() {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
    private val app get() = application as JobShoutApplication
    private var ringtone: Ringtone? = null
    private var ringback: ToneGenerator? = null
    private var talking = false

    /** Turns the screen off at the ear. */
    private var ear: PowerManager.WakeLock? = null

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onCreate() {
        super.onCreate()
        val power = getSystemService(PowerManager::class.java)
        if (power.isWakeLockLevelSupported(PowerManager.PROXIMITY_SCREEN_OFF_WAKE_LOCK)) {
            ear = power.newWakeLock(PowerManager.PROXIMITY_SCREEN_OFF_WAKE_LOCK, "jobshout:call").apply { setReferenceCounted(false) }
        }
        scope.launch { app.calls.call.collect(::show) }
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (intent?.action == ACTION_END) app.calls.end()
        // Android wants a notification for every start, even if the call is over.
        else if (app.calls.call.value == null) {
            foreground(notification(this, Call("", "JobShout", Phase.CONNECTING)), false)
            finish()
        }
        return START_NOT_STICKY
    }

    private fun show(call: Call?) {
        if (call == null) return finish()
        val incoming = call.phase == Phase.INCOMING
        foreground(notification(this, call), !incoming)
        if (incoming) ring() else {
            silence()
            if (!talking) {
                talking = true
                app.media.talk()
            }
        }
        if (call.phase == Phase.RINGING) {
            if (ringback == null) ringback = runCatching { ToneGenerator(AudioManager.STREAM_VOICE_CALL, 60) }.getOrNull()
                ?.also { it.startTone(ToneGenerator.TONE_SUP_RINGTONE) }
        } else hushRingback()
        ear?.let { if (!incoming && !call.speaker) it.acquire(MAX_CALL) else if (it.isHeld) it.release() }
    }

    private fun foreground(n: Notification, microphone: Boolean) {
        val mic = microphone && ContextCompat.checkSelfPermission(this, Manifest.permission.RECORD_AUDIO) == PackageManager.PERMISSION_GRANTED
        val type = when {
            Build.VERSION.SDK_INT < Build.VERSION_CODES.R -> 0
            mic -> ServiceInfo.FOREGROUND_SERVICE_TYPE_PHONE_CALL or ServiceInfo.FOREGROUND_SERVICE_TYPE_MICROPHONE
            else -> ServiceInfo.FOREGROUND_SERVICE_TYPE_PHONE_CALL
        }
        try {
            ServiceCompat.startForeground(this, ID, n, type)
        } catch (e: Exception) {
            // Without it the call goes on while the app is open.
            Log.w("JobShout", "call service: ${e.message}")
        }
    }

    /** Rings as the phone's settings say: aloud, by shaking, or not at all. */
    private fun ring() {
        if (ringtone != null) return
        val mode = getSystemService(AudioManager::class.java).ringerMode
        ringtone = RingtoneManager.getRingtone(this, RingtoneManager.getActualDefaultRingtoneUri(this, RingtoneManager.TYPE_RINGTONE))?.apply {
            audioAttributes = RINGING
            isLooping = true
            if (mode == AudioManager.RINGER_MODE_NORMAL) play()
        }
        if (mode != AudioManager.RINGER_MODE_SILENT) {
            @Suppress("DEPRECATION")
            getSystemService(Vibrator::class.java).vibrate(VibrationEffect.createWaveform(longArrayOf(0, 800, 1200), 0), RINGING)
        }
    }

    private fun silence() {
        ringtone?.stop()
        ringtone = null
        getSystemService(Vibrator::class.java).cancel()
    }

    private fun hushRingback() {
        ringback?.release()
        ringback = null
    }

    private fun finish() {
        silence()
        hushRingback()
        ServiceCompat.stopForeground(this, ServiceCompat.STOP_FOREGROUND_REMOVE)
        stopSelf()
    }

    override fun onDestroy() {
        scope.cancel()
        silence()
        hushRingback()
        ear?.let { if (it.isHeld) it.release() }
        if (talking) app.media.quiet()
        super.onDestroy()
    }

    companion object {
        const val ACTION_END = "com.jobshout.app.END_CALL"
        private const val ID = 41
        private const val RINGS = "calls"
        private const val ONGOING = "ongoing-call"
        private const val MAX_CALL = 4 * 60 * 60 * 1000L
        private val RINGING = AudioAttributes.Builder()
            .setUsage(AudioAttributes.USAGE_NOTIFICATION_RINGTONE)
            .setContentType(AudioAttributes.CONTENT_TYPE_SONIFICATION).build()

        fun createChannels(context: Context) {
            val nm = context.getSystemService(NotificationManager::class.java)
            nm.createNotificationChannel(NotificationChannel(RINGS, "Incoming calls", NotificationManager.IMPORTANCE_HIGH).apply {
                description = "Someone is calling you on JobShout"
                setSound(null, null) // the service rings, until the call is taken
                lockscreenVisibility = Notification.VISIBILITY_PUBLIC
            })
            nm.createNotificationChannel(NotificationChannel(ONGOING, "Calls in progress", NotificationManager.IMPORTANCE_LOW))
        }

        /** Called when a call begins, also from a push while the app is closed. */
        fun start(context: Context, call: Call?) {
            try {
                ContextCompat.startForegroundService(context, Intent(context, CallService::class.java))
            } catch (e: IllegalStateException) {
                // Android refuses if the push was not urgent enough: a notification still rings.
                Log.w("JobShout", "call service not started: ${e.message}")
                if (call == null) return
                try {
                    NotificationManagerCompat.from(context).notify(ID, notification(context, call))
                } catch (e: SecurityException) {
                    Log.w("JobShout", "call not shown", e)
                }
                // Answered, the app is open and may start it. Over, there is no
                // service to take the notification away.
                val calls = (context.applicationContext as JobShoutApplication).calls
                ProcessLifecycleOwner.get().lifecycleScope.launch {
                    val next = calls.call.first { it?.phase != Phase.INCOMING }
                    NotificationManagerCompat.from(context).cancel(ID)
                    if (next != null) start(context, next)
                }
            }
        }

        private fun notification(context: Context, call: Call): Notification {
            val open = PendingIntent.getActivity(context, 1, CallActivity.intent(context), FLAGS)
            val answer = PendingIntent.getActivity(context, 2, CallActivity.intent(context, answer = true), FLAGS)
            val end = PendingIntent.getService(context, 3, Intent(context, CallService::class.java).setAction(ACTION_END), FLAGS)
            val name = call.name.ifBlank { "JobShout call" }
            val who = Person.Builder().setName(name).setImportant(true).build()
            val incoming = call.phase == Phase.INCOMING
            return NotificationCompat.Builder(context, if (incoming) RINGS else ONGOING)
                .setSmallIcon(R.drawable.ic_notification)
                .setContentTitle(name)
                .setContentText(if (call.fromAi) "From the AI Receptionist" else "JobShout call")
                .setStyle(if (incoming) NotificationCompat.CallStyle.forIncomingCall(who, end, answer) else NotificationCompat.CallStyle.forOngoingCall(who, end))
                .setCategory(NotificationCompat.CATEGORY_CALL)
                .setPriority(if (incoming) NotificationCompat.PRIORITY_MAX else NotificationCompat.PRIORITY_LOW)
                .setVisibility(NotificationCompat.VISIBILITY_PUBLIC)
                .setContentIntent(open)
                .setFullScreenIntent(open, incoming)
                .setOngoing(true)
                .apply { call.since?.let { setUsesChronometer(true).setWhen(it.toEpochMilli()) } }
                .build()
        }

        private const val FLAGS = PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT
    }
}
