import Foundation
import JobShoutCalls
import JobShoutCore
@preconcurrency import PushKit

/// Wakes the app for a call when it is closed or the iPhone is locked. Made as
/// the app launches, before there is any screen: iOS may start it only for this.
@MainActor final class VoIPPush: NSObject {
    private let registry = PKPushRegistry(queue: .main)
    private let center: CallCenter
    private let changed: @MainActor (Data?) -> Void

    /// `changed` gets this install's token, or nil when it is no longer good.
    init(center: CallCenter, changed: @escaping @MainActor (Data?) -> Void) {
        self.center = center
        self.changed = changed
        super.init()
        registry.delegate = self
        registry.desiredPushTypes = [.voIP]
    }
}

// The registry calls on the main queue, which it was given above.
extension VoIPPush: PKPushRegistryDelegate {
    nonisolated func pushRegistry(_ registry: PKPushRegistry, didUpdate credentials: PKPushCredentials, for type: PKPushType) {
        guard type == .voIP else { return }
        let token = credentials.token
        MainActor.assumeIsolated { changed(token) }
    }

    nonisolated func pushRegistry(_ registry: PKPushRegistry, didInvalidatePushTokenFor type: PKPushType) {
        MainActor.assumeIsolated { changed(nil) }
    }

    nonisolated func pushRegistry(
        _ registry: PKPushRegistry, didReceiveIncomingPushWith payload: PKPushPayload, for type: PKPushType,
        completion: @escaping () -> Void
    ) {
        defer { completion() }
        guard type == .voIP else { return }
        // Shown before this returns, even if the payload makes no sense: iOS
        // ends an app that is woken and shows no call.
        let p = payload.dictionaryPayload
        let id = p["call"] as? String ?? UUID().uuidString
        let name = p["name"] as? String ?? ""
        let ai = p["ai"] as? Bool ?? false
        MainActor.assumeIsolated { center.pushed(id, name: name, fromAI: ai) }
    }
}
