package com.jobshout.app

import android.app.Application
import android.os.Build
import androidx.lifecycle.DefaultLifecycleObserver
import androidx.lifecycle.LifecycleOwner
import androidx.lifecycle.ProcessLifecycleOwner
import com.jobshout.app.platform.KeystoreTokenStore
import com.jobshout.app.push.Push
import com.jobshout.kit.AppEnvironment
import com.jobshout.kit.auth.DeviceDescriptor

class JobShoutApplication : Application() {
    lateinit var model: AppModel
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
        if (Push.configure(this)) model.pushToken = { Push.token() }
        model.start()

        ProcessLifecycleOwner.get().lifecycle.addObserver(object : DefaultLifecycleObserver {
            override fun onStart(owner: LifecycleOwner) = model.noteBecameActive()
            override fun onStop(owner: LifecycleOwner) = model.noteWentToBackground()
        })
    }
}
