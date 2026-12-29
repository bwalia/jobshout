import JobShoutAuth
import JobShoutCalls
import JobShoutCore
import JobShoutFeatures
import SwiftUI
import UIKit
import UserNotifications

@main
struct JobShoutApp: App {
    @UIApplicationDelegateAdaptor(AppDelegate.self) private var delegate
    @Environment(\.scenePhase) private var scenePhase
    @State private var app: AppModel

    init() {
        var environment = AppEnvironment.fromBundle()
        #if DEBUG
        // Point a debug build elsewhere without rebuilding, e.g.
        // SIMCTL_CHILD_JOBSHOUT_ENVIRONMENT=local xcrun simctl launch …
        if let raw = ProcessInfo.processInfo.environment["JOBSHOUT_ENVIRONMENT"],
           let override = AppEnvironment(rawValue: raw) {
            environment = override
        }
        #endif
        let app = AppModel(
            environment: environment,
            store: KeychainTokenStore(account: environment.rawValue),
            device: .current(name: UIDevice.current.name))
        _app = State(initialValue: app)
        // Here and not in a view: iOS may start the app only to ring.
        delegate.app = app
    }

    var body: some Scene {
        WindowGroup {
            RootView()
                .environment(app)
                .task {
                    await app.start()
                }
                .onChange(of: app.phase, initial: true) { _, phase in
                    if phase == .signedIn { Push.enable() }
                }
                .onChange(of: scenePhase) { _, phase in
                    if phase == .active { app.noteBecameActive() }
                    // Not .inactive, as under the notification shade.
                    if phase == .active { app.setForeground(true) }
                    if phase == .background { app.setForeground(false) }
                }
        }
    }
}

final class AppDelegate: NSObject, UIApplicationDelegate, UNUserNotificationCenterDelegate {
    var app: AppModel?
    private var voip: VoIPPush?

    func application(
        _ application: UIApplication,
        didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]? = nil
    ) -> Bool {
        UNUserNotificationCenter.current().delegate = self
        startPhone()
        return true
    }

    /// Nothing of it shows unless the server says this person has a phone.
    private func startPhone() {
        guard let app else { return }
        let system = CallKitCalls()
        let calls = app.useCalls { CallCenter(transport: $0, maker: WebRTCMaker(), system: system) }
        system.center = calls
        voip = VoIPPush(center: calls) { token in app.didRegisterForVoIP(token: token, sandbox: Push.sandbox) }
    }

    func application(_ application: UIApplication, didRegisterForRemoteNotificationsWithDeviceToken deviceToken: Data) {
        Task { @MainActor in app?.didRegisterForPush(token: deviceToken, sandbox: Push.sandbox) }
    }

    func application(_ application: UIApplication, didFailToRegisterForRemoteNotificationsWithError error: Error) {
        Log.push.notice("APNs registration failed: \(error.localizedDescription, privacy: .public)")
    }

    // MARK: UNUserNotificationCenterDelegate
    // Delegate methods are nonisolated (Swift 6); hop to MainActor for AppModel.

    nonisolated func userNotificationCenter(
        _ center: UNUserNotificationCenter,
        didReceive response: UNNotificationResponse,
        withCompletionHandler completionHandler: @escaping () -> Void
    ) {
        let type = response.notification.request.content.userInfo["type"] as? String
        Task { @MainActor in
            if type == "phone_missed" { self.app?.openPhoneFromNotification() } else { self.app?.openApprovalsFromNotification(type: type) }
        }
        completionHandler()
    }

    nonisolated func userNotificationCenter(
        _ center: UNUserNotificationCenter,
        willPresent notification: UNNotification,
        withCompletionHandler completionHandler: @escaping (UNNotificationPresentationOptions) -> Void
    ) {
        // Foreground: still show banner; Work/Approvals also refetch via WS.
        completionHandler([.banner, .badge, .sound])
    }
}

enum Push {
    /// Which of Apple's gateways this build's tokens are for.
    #if DEBUG
    static let sandbox = true
    #else
    static let sandbox = false
    #endif

    /// Provisional authorisation: notifications arrive quietly in Notification
    /// Centre without a permission prompt, and the user can promote them to
    /// alerts from there. Nobody is asked before they've seen what they get.
    @MainActor static func enable() {
        Task {
            _ = try? await UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .badge, .sound, .provisional])
            UIApplication.shared.registerForRemoteNotifications()
        }
    }
}
