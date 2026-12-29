import AVFAudio
import CallKit
import JobShoutCalls
import JobShoutCore
import UIKit
@preconcurrency import WebRTC

/// Calls on the iPhone's own call screens: locked, in other apps, on the
/// headset's button and in the Phone app's list.
@MainActor final class CallKitCalls: NSObject, SystemCalls {
    weak var center: CallCenter?
    private let provider: CXProvider
    private let controller = CXCallController()
    /// Time to tell the server of a goodbye after the call screen has closed.
    private var background = UIBackgroundTaskIdentifier.invalid

    override init() {
        let c = CXProviderConfiguration()
        c.supportsVideo = false
        c.maximumCallGroups = 1
        c.maximumCallsPerCallGroup = 1
        c.supportedHandleTypes = [.generic]
        provider = CXProvider(configuration: c)
        super.init()
        provider.setDelegate(self, queue: .main)
    }

    private func update(_ name: String) -> CXCallUpdate {
        let u = CXCallUpdate()
        u.remoteHandle = CXHandle(type: .generic, value: name.isEmpty ? "JobShout" : name)
        u.localizedCallerName = name.isEmpty ? "JobShout call" : name
        u.hasVideo = false
        u.supportsHolding = false
        u.supportsGrouping = false
        u.supportsUngrouping = false
        u.supportsDTMF = false
        return u
    }

    private func ask(_ action: CXAction, _ failed: (@MainActor @Sendable () -> Void)? = nil) {
        controller.request(CXTransaction(action: action)) { error in
            guard let error else { return }
            Log.calls.notice("callkit: \(error.localizedDescription, privacy: .public)")
            if let failed { Task { @MainActor in failed() } }
        }
    }

    // MARK: SystemCalls

    func incoming(_ id: UUID, name: String, refused: @escaping @MainActor () -> Void) {
        #if targetEnvironment(simulator)
        return askInSimulator(name)
        #else
        WebRTCMaker.prepareAudio()
        provider.reportNewIncomingCall(with: id, update: update(name)) { error in
            guard let error else { return }
            Log.calls.notice("not shown: \(error.localizedDescription, privacy: .public)")
            Task { @MainActor in refused() }
        }
        #endif
    }

    #if targetEnvironment(simulator)
    private var question: UIAlertController?

    /// The simulator has no screen for incoming calls: it ends them at once.
    private func askInSimulator(_ name: String) {
        let alert = UIAlertController(title: name, message: "JobShout call", preferredStyle: .alert)
        alert.addAction(UIAlertAction(title: "Reject", style: .destructive) { [weak self] _ in self?.center?.end() })
        alert.addAction(UIAlertAction(title: "Accept", style: .default) { [weak self] _ in
            WebRTCMaker.prepareAudio()
            RTCAudioSession.sharedInstance().isAudioEnabled = true
            self?.center?.accept()
        })
        question = alert
        let scene = UIApplication.shared.connectedScenes.first as? UIWindowScene
        scene?.keyWindow?.rootViewController?.present(alert, animated: true)
    }
    #endif

    func outgoing(_ id: UUID, name: String) {
        let action = CXStartCallAction(call: id, handle: CXHandle(type: .generic, value: name))
        action.contactIdentifier = nil
        // As with a call on the mobile network that cannot be interrupted.
        ask(action) { [weak self] in self?.center?.end() }
        provider.reportCall(with: id, updated: update(name))
    }

    func connecting(_ id: UUID) { provider.reportOutgoingCall(with: id, startedConnectingAt: nil) }
    func connected(_ id: UUID) { provider.reportOutgoingCall(with: id, connectedAt: nil) }

    func ended(_ id: UUID, _ why: CallEnd) {
        holdOn()
        #if targetEnvironment(simulator)
        question?.dismiss(animated: true)
        #endif
        let reason: CXCallEndedReason = switch why {
        case .remote: .remoteEnded
        case .unanswered: .unanswered
        case .elsewhere: .answeredElsewhere
        case .failed: .failed
        }
        provider.reportCall(with: id, endedAt: nil, reason: reason)
    }

    func finish(_ id: UUID) {
        holdOn()
        ask(CXEndCallAction(call: id))
    }

    func muted(_ id: UUID, _ on: Bool) { ask(CXSetMutedCallAction(call: id, muted: on)) }

    private func holdOn() {
        guard background == .invalid else { return }
        background = UIApplication.shared.beginBackgroundTask { [weak self] in self?.letGo() }
        Task {
            try? await Task.sleep(for: .seconds(10))
            letGo()
        }
    }

    private func letGo() {
        guard background != .invalid else { return }
        UIApplication.shared.endBackgroundTask(background)
        background = .invalid
    }
}

// The provider calls on the main queue, which it was given above.
extension CallKitCalls: CXProviderDelegate {
    nonisolated func providerDidReset(_ provider: CXProvider) {
        MainActor.assumeIsolated { center?.end() }
    }

    nonisolated func provider(_ provider: CXProvider, perform action: CXStartCallAction) {
        MainActor.assumeIsolated { WebRTCMaker.prepareAudio() }
        action.fulfill()
        #if targetEnvironment(simulator)
        // It never says that the audio is ours (didActivate).
        RTCAudioSession.sharedInstance().isAudioEnabled = true
        #endif
    }

    nonisolated func provider(_ provider: CXProvider, perform action: CXAnswerCallAction) {
        let id = action.callUUID
        let ok = MainActor.assumeIsolated {
            guard let center, center.call?.systemID == id else { return false }
            WebRTCMaker.prepareAudio()
            center.accept()
            return true
        }
        if ok { action.fulfill() } else { action.fail() }
    }

    nonisolated func provider(_ provider: CXProvider, perform action: CXEndCallAction) {
        let id = action.callUUID
        MainActor.assumeIsolated {
            holdOn()
            if center?.call?.systemID == id { center?.end() }
        }
        action.fulfill()
    }

    nonisolated func provider(_ provider: CXProvider, perform action: CXSetMutedCallAction) {
        let (id, on) = (action.callUUID, action.isMuted)
        MainActor.assumeIsolated { if center?.call?.systemID == id { center?.setMuted(on) } }
        action.fulfill()
    }

    nonisolated func provider(_ provider: CXProvider, didActivate audioSession: AVAudioSession) {
        let audio = RTCAudioSession.sharedInstance()
        audio.audioSessionDidActivate(audioSession)
        audio.isAudioEnabled = true
    }

    nonisolated func provider(_ provider: CXProvider, didDeactivate audioSession: AVAudioSession) {
        let audio = RTCAudioSession.sharedInstance()
        audio.audioSessionDidDeactivate(audioSession)
        audio.isAudioEnabled = false
    }
}
