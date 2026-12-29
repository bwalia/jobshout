package com.jobshout.app.calls

import android.Manifest
import android.content.Context
import android.content.pm.PackageManager
import android.media.AudioAttributes
import android.media.AudioDeviceInfo
import android.media.AudioFocusRequest
import android.media.AudioManager
import android.os.Build
import android.os.Handler
import android.os.Looper
import androidx.core.content.ContextCompat
import com.jobshout.kit.calls.CallMedia
import com.jobshout.kit.calls.CallMediaMaker
import com.jobshout.kit.calls.CallMediaState
import com.jobshout.kit.calls.Candidate
import com.jobshout.kit.calls.Ice
import com.jobshout.kit.calls.SessionDescription
import kotlinx.coroutines.suspendCancellableCoroutine
import org.webrtc.AudioTrack
import org.webrtc.DataChannel
import org.webrtc.IceCandidate
import org.webrtc.MediaConstraints
import org.webrtc.MediaStream
import org.webrtc.PeerConnection
import org.webrtc.PeerConnectionFactory
import org.webrtc.SdpObserver
import org.webrtc.audio.JavaAudioDeviceModule
import kotlin.coroutines.resume
import kotlin.coroutines.resumeWithException
import org.webrtc.SessionDescription as Sdp

/** Makes the sound of a call. */
class WebRtcMaker(private val context: Context) : CallMediaMaker {
    private val audio = context.getSystemService(AudioManager::class.java)

    // Loads a native library, so not before the first call.
    private val factory by lazy {
        PeerConnectionFactory.initialize(PeerConnectionFactory.InitializationOptions.builder(context).createInitializationOptions())
        PeerConnectionFactory.builder()
            .setAudioDeviceModule(JavaAudioDeviceModule.builder(context).createAudioDeviceModule())
            .createPeerConnectionFactory()
    }

    private val focus = AudioFocusRequest.Builder(AudioManager.AUDIOFOCUS_GAIN_TRANSIENT_EXCLUSIVE)
        .setAudioAttributes(AudioAttributes.Builder()
            .setUsage(AudioAttributes.USAGE_VOICE_COMMUNICATION)
            .setContentType(AudioAttributes.CONTENT_TYPE_SPEECH).build())
        .setOnAudioFocusChangeListener {}
        .build()

    override fun microphone() =
        ContextCompat.checkSelfPermission(context, Manifest.permission.RECORD_AUDIO) == PackageManager.PERMISSION_GRANTED

    override fun make(ice: Ice): CallMedia = WebRtcMedia(factory, ice)

    /** The phone's audio is for talking, from answering or calling until [quiet]. */
    fun talk() {
        audio.requestAudioFocus(focus)
        audio.mode = AudioManager.MODE_IN_COMMUNICATION
    }

    fun quiet() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) audio.clearCommunicationDevice()
        else @Suppress("DEPRECATION") { audio.isSpeakerphoneOn = false }
        audio.mode = AudioManager.MODE_NORMAL
        audio.abandonAudioFocusRequest(focus)
    }

    override fun speaker(on: Boolean) {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.S) {
            @Suppress("DEPRECATION")
            audio.isSpeakerphoneOn = on
            return
        }
        // Off: back to what the phone picks, a headset if there is one.
        if (!on) return audio.clearCommunicationDevice()
        audio.availableCommunicationDevices.firstOrNull { it.type == AudioDeviceInfo.TYPE_BUILTIN_SPEAKER }
            ?.let { audio.setCommunicationDevice(it) }
    }
}

/** The connection to the other phone or browser. */
private class WebRtcMedia(factory: PeerConnectionFactory, ice: Ice) : CallMedia {
    override var onCandidate: ((Candidate) -> Unit)? = null
    override var onState: ((CallMediaState) -> Unit)? = null

    private val main = Handler(Looper.getMainLooper())
    private val source = factory.createAudioSource(MediaConstraints())
    private val microphone: AudioTrack = factory.createAudioTrack("audio", source)
    private var closed = false

    // WebRTC calls from threads of its own.
    private val events = object : PeerConnection.Observer {
        override fun onIceCandidate(c: IceCandidate) {
            main.post { onCandidate?.invoke(Candidate(c.sdp, c.sdpMid, c.sdpMLineIndex)) }
        }

        override fun onConnectionChange(state: PeerConnection.PeerConnectionState) {
            val s = when (state) {
                PeerConnection.PeerConnectionState.CONNECTED -> CallMediaState.CONNECTED
                PeerConnection.PeerConnectionState.DISCONNECTED -> CallMediaState.DISCONNECTED
                PeerConnection.PeerConnectionState.FAILED -> CallMediaState.FAILED
                else -> return
            }
            main.post { onState?.invoke(s) }
        }

        override fun onSignalingChange(state: PeerConnection.SignalingState) {}
        override fun onIceConnectionChange(state: PeerConnection.IceConnectionState) {}
        override fun onIceConnectionReceivingChange(receiving: Boolean) {}
        override fun onIceGatheringChange(state: PeerConnection.IceGatheringState) {}
        override fun onIceCandidatesRemoved(candidates: Array<out IceCandidate>) {}
        override fun onAddStream(stream: MediaStream) {}
        override fun onRemoveStream(stream: MediaStream) {}
        override fun onDataChannel(channel: DataChannel) {}
        override fun onRenegotiationNeeded() {}
    }

    private val connection: PeerConnection =
        factory.createPeerConnection(configuration(ice), events) ?: error("no connection")

    init {
        connection.addTrack(microphone, listOf("call"))
    }

    private fun configuration(ice: Ice) = PeerConnection.RTCConfiguration(ice.servers.map {
        PeerConnection.IceServer.builder(it.urls).setUsername(it.username.orEmpty()).setPassword(it.credential.orEmpty()).createIceServer()
    }).apply {
        sdpSemantics = PeerConnection.SdpSemantics.UNIFIED_PLAN
        bundlePolicy = PeerConnection.BundlePolicy.MAXBUNDLE
        // Finds new addresses by itself when Wi-Fi goes and the mobile network takes over.
        continualGatheringPolicy = PeerConnection.ContinualGatheringPolicy.GATHER_CONTINUALLY
        iceTransportsType = if (ice.relay == true) PeerConnection.IceTransportsType.RELAY else PeerConnection.IceTransportsType.ALL
    }

    override fun use(ice: Ice) {
        connection.setConfiguration(configuration(ice))
    }

    override suspend fun offer(restart: Boolean): SessionDescription {
        if (restart) connection.restartIce()
        val sdp = made { connection.createOffer(it, MediaConstraints()) }
        done { connection.setLocalDescription(it, sdp) }
        return SessionDescription("offer", sdp.description)
    }

    override suspend fun answer(offer: SessionDescription): SessionDescription {
        done { connection.setRemoteDescription(it, Sdp(Sdp.Type.OFFER, offer.sdp)) }
        val sdp = made { connection.createAnswer(it, MediaConstraints()) }
        done { connection.setLocalDescription(it, sdp) }
        return SessionDescription("answer", sdp.description)
    }

    override suspend fun accept(answer: SessionDescription) =
        done { connection.setRemoteDescription(it, Sdp(Sdp.Type.ANSWER, answer.sdp)) }

    override suspend fun add(candidate: Candidate) {
        connection.addIceCandidate(IceCandidate(candidate.sdpMid, candidate.sdpMLineIndex ?: 0, candidate.candidate))
    }

    override fun mute(on: Boolean) {
        microphone.setEnabled(!on)
    }

    override suspend fun relayed(): Boolean? = if (closed) null else suspendCancellableCoroutine { cont ->
        connection.getStats { report ->
            val stats = report.statsMap
            val pair = stats.values.firstOrNull { it.type == "transport" }?.members?.get("selectedCandidatePairId")?.let { stats[it] }
            cont.resume(pair?.let { p ->
                listOf("localCandidateId", "remoteCandidateId").any { stats[p.members[it]]?.members?.get("candidateType") == "relay" }
            })
        }
    }

    override fun close() {
        if (closed) return
        closed = true
        connection.dispose() // with its tracks
        source.dispose()
    }

    private suspend fun made(start: (SdpObserver) -> Unit): Sdp = suspendCancellableCoroutine { cont ->
        start(Observer({ cont.resume(it) }, {}, { cont.resumeWithException(IllegalStateException(it)) }))
    }

    private suspend fun done(start: (SdpObserver) -> Unit): Unit = suspendCancellableCoroutine { cont ->
        start(Observer({}, { cont.resume(Unit) }, { cont.resumeWithException(IllegalStateException(it)) }))
    }

    private class Observer(val made: (Sdp) -> Unit, val set: () -> Unit, val failed: (String?) -> Unit) : SdpObserver {
        override fun onCreateSuccess(sdp: Sdp) = made(sdp)
        override fun onSetSuccess() = set()
        override fun onCreateFailure(why: String?) = failed(why)
        override fun onSetFailure(why: String?) = failed(why)
    }
}
