package com.jobshout.app

import android.app.Application
import android.net.ConnectivityManager
import android.net.Network
import android.os.Build
import androidx.lifecycle.DefaultLifecycleObserver
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleOwner
import androidx.lifecycle.ProcessLifecycleOwner
import com.jobshout.app.calls.CallActivity
import com.jobshout.app.calls.CallService
import com.jobshout.app.calls.WebRtcMaker
import com.jobshout.app.platform.KeystoreTokenStore
import com.jobshout.app.push.Push
import com.jobshout.kit.AppEnvironment
import com.jobshout.kit.auth.DeviceDescriptor
import com.jobshout.kit.calls.CallCenter

class JobShoutApplication : Application() {
    lateinit var model: AppModel
        private set

    /** The internet phone. It shows only if the server gives this person one. */
    lateinit var calls: CallCenter
        private set
    lateinit var media: WebRtcMaker
        private set

    override fun onCreate() {
        super.onCreate()
        val env = AppEnvironment.from(BuildConfig.JOBSHOUT_ENVIRONMENT).also {
            if (it == AppEnvironment.LOCAL) it.localHost = BuildConfig.JOBSHOUT_LOCAL_HOST
        }
        val device = DeviceDescriptor(
            name = listOf(Build.MANUFACTURER.replaceFirstChar { it.uppercase() }, Build.MODEL)
                .distinct().joinToString(" ").take(255),
            appVersion = "${BuildConfig.VERSION_NAME} (${BuildConfig.VERSION_CODE})",
        )
        model = AppModel(env, KeystoreTokenStore(this), device)
        media = WebRtcMaker(this)
        calls = model.useCalls(media) { call ->
            CallService.start(this, call)
            // In the app the call opens at once. Elsewhere its notification does that.
            val open = ProcessLifecycleOwner.get().lifecycle.currentState.isAtLeast(Lifecycle.State.STARTED)
            if (open) startActivity(CallActivity.intent(this))
        }
        CallService.createChannels(this)
        getSystemService(ConnectivityManager::class.java).registerDefaultNetworkCallback(object : ConnectivityManager.NetworkCallback() {
            override fun onAvailable(network: Network) = model.networkChanged()
        })
        if (Push.configure(this)) model.pushToken = { Push.token() }
        model.start()

        ProcessLifecycleOwner.get().lifecycle.addObserver(object : DefaultLifecycleObserver {
            override fun onStart(owner: LifecycleOwner) = model.noteBecameActive()
            override fun onStop(owner: LifecycleOwner) = model.noteWentToBackground()
        })
    }
}
