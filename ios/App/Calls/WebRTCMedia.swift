import AVFAudio
import JobShoutCalls
import JobShoutCore
@preconcurrency import WebRTC

/// Makes the sound of a call. CallKit says when the phone's audio is ours
/// (`CallKitCalls`), so WebRTC must not take it by itself.
@MainActor final class WebRTCMaker: CallMediaMaker {
    private let factory: RTCPeerConnectionFactory

    init() {
        RTCInitializeSSL()
        factory = RTCPeerConnectionFactory()
        let audio = RTCAudioSession.sharedInstance()
        audio.useManualAudio = true
        audio.isAudioEnabled = false
    }

    func microphone() async -> Bool { await AVAudioApplication.requestRecordPermission() }

    func make(_ ice: ICE) throws -> any CallMedia { try WebRTCMedia(factory, ice) }

    func speaker(_ on: Bool) {
        let audio = RTCAudioSession.sharedInstance()
        audio.lockForConfiguration()
        defer { audio.unlockForConfiguration() }
        do { try audio.overrideOutputAudioPort(on ? .speaker : .none) } catch {
            Log.calls.error("speaker: \(error.localizedDescription, privacy: .public)")
        }
    }

    /// How the phone's audio is to be used, before CallKit switches it on.
    static func prepareAudio() {
        let c = RTCAudioSessionConfiguration.webRTC()
        c.category = AVAudioSession.Category.playAndRecord.rawValue
        c.mode = AVAudioSession.Mode.voiceChat.rawValue
        c.categoryOptions = [.allowBluetoothHFP]
        RTCAudioSessionConfiguration.setWebRTC(c)
        let audio = RTCAudioSession.sharedInstance()
        audio.lockForConfiguration()
        defer { audio.unlockForConfiguration() }
        do { try audio.setConfiguration(c) } catch {
            Log.calls.error("audio: \(error.localizedDescription, privacy: .public)")
        }
    }
}

/// The connection to the other phone or browser.
@MainActor final class WebRTCMedia: NSObject, CallMedia {
    struct Failed: Error { let step: String }

    var onCandidate: ((Candidate) -> Void)?
    var onState: ((CallMediaState) -> Void)?
    private let connection: RTCPeerConnection
    private let microphone: RTCAudioTrack
    private let events = Events()
    private static let audioOnly = RTCMediaConstraints(mandatoryConstraints: ["OfferToReceiveAudio": "true", "OfferToReceiveVideo": "false"], optionalConstraints: nil)

    init(_ factory: RTCPeerConnectionFactory, _ ice: ICE) throws {
        let plain = RTCMediaConstraints(mandatoryConstraints: nil, optionalConstraints: nil)
        guard let pc = factory.peerConnection(with: Self.configuration(ice), constraints: plain, delegate: events) else {
            throw Failed(step: "connection")
        }
        connection = pc
        microphone = factory.audioTrack(with: factory.audioSource(with: plain), trackId: "audio")
        super.init()
        pc.add(microphone, streamIds: ["call"])
        events.media = self
    }

    private static func configuration(_ ice: ICE) -> RTCConfiguration {
        let c = RTCConfiguration()
        c.sdpSemantics = .unifiedPlan
        c.bundlePolicy = .maxBundle
        // Finds new addresses by itself when Wi-Fi goes and the mobile network takes over.
        c.continualGatheringPolicy = .gatherContinually
        c.iceTransportPolicy = ice.relay == true ? .relay : .all
        c.iceServers = ice.servers.map { RTCIceServer(urlStrings: $0.urls, username: $0.username, credential: $0.credential) }
        return c
    }

    func use(_ ice: ICE) { connection.setConfiguration(Self.configuration(ice)) }

    func offer(restart: Bool) async throws -> SessionDescription {
        if restart { connection.restartIce() }
        let sdp = try await connection.offer(for: Self.audioOnly)
        try await connection.setLocalDescription(sdp)
        return .init(type: "offer", sdp: sdp.sdp)
    }

    func answer(_ offer: SessionDescription) async throws -> SessionDescription {
        try await connection.setRemoteDescription(.init(type: .offer, sdp: offer.sdp))
        let sdp = try await connection.answer(for: Self.audioOnly)
        try await connection.setLocalDescription(sdp)
        return .init(type: "answer", sdp: sdp.sdp)
    }

    func accept(_ answer: SessionDescription) async throws {
        try await connection.setRemoteDescription(.init(type: .answer, sdp: answer.sdp))
    }

    func add(_ candidate: Candidate) async throws {
        try await connection.add(RTCIceCandidate(sdp: candidate.candidate, sdpMLineIndex: candidate.sdpMLineIndex ?? 0, sdpMid: candidate.sdpMid))
    }

    func mute(_ on: Bool) { microphone.isEnabled = !on }

    func relayed() async -> Bool? {
        let stats = await connection.statistics().statistics
        guard let transport = stats.values.first(where: { $0.type == "transport" }),
              let pairID = transport.values["selectedCandidatePairId"] as? String, let pair = stats[pairID] else { return nil }
        return ["localCandidateId", "remoteCandidateId"].contains { side in
            (pair.values[side] as? String).flatMap { stats[$0]?.values["candidateType"] as? String } == "relay"
        }
    }

    func close() {
        events.media = nil
        connection.close()
    }

    /// WebRTC calls from threads of its own.
    private final class Events: NSObject, RTCPeerConnectionDelegate, @unchecked Sendable {
        @MainActor weak var media: WebRTCMedia?

        func peerConnection(_ pc: RTCPeerConnection, didGenerate c: RTCIceCandidate) {
            let candidate = Candidate(candidate: c.sdp, sdpMid: c.sdpMid, sdpMLineIndex: c.sdpMLineIndex)
            Task { @MainActor in media?.onCandidate?(candidate) }
        }

        func peerConnection(_ pc: RTCPeerConnection, didChange state: RTCPeerConnectionState) {
            let s: CallMediaState
            switch state {
            case .connected: s = .connected
            case .disconnected: s = .disconnected
            case .failed: s = .failed
            default: return
            }
            Task { @MainActor in media?.onState?(s) }
        }

        func peerConnection(_ pc: RTCPeerConnection, didChange stateChanged: RTCSignalingState) {}
        func peerConnection(_ pc: RTCPeerConnection, didAdd stream: RTCMediaStream) {}
        func peerConnection(_ pc: RTCPeerConnection, didRemove stream: RTCMediaStream) {}
        func peerConnectionShouldNegotiate(_ pc: RTCPeerConnection) {}
        func peerConnection(_ pc: RTCPeerConnection, didChange newState: RTCIceConnectionState) {}
        func peerConnection(_ pc: RTCPeerConnection, didChange newState: RTCIceGatheringState) {}
        func peerConnection(_ pc: RTCPeerConnection, didRemove candidates: [RTCIceCandidate]) {}
        func peerConnection(_ pc: RTCPeerConnection, didOpen dataChannel: RTCDataChannel) {}
    }
}
