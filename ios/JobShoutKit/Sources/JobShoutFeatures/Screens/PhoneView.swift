#if os(iOS)
import AVFAudio
import JobShoutAPI
import JobShoutCalls
import SwiftUI

typealias PhonePerson = Components.Schemas.PhonePerson
typealias PhoneCall = Components.Schemas.PhoneCall

/// Who can be called, and the calls so far.
struct PhoneView: View {
    @Environment(AppModel.self) private var app
    @Environment(\.openURL) private var openURL
    let calls: CallCenter
    @State private var people: [PhonePerson]?
    @State private var history: [PhoneCall] = []
    @State private var error: String?
    @State private var microphone = AVAudioApplication.shared.recordPermission

    var body: some View {
        List {
            if microphone != .granted {
                Section {
                    Button { Task { await askForMicrophone() } } label: {
                        Label("Allow the microphone", systemImage: "mic")
                    }
                    .accessibilityIdentifier("phone-microphone")
                } footer: {
                    Text("Do this now: while your iPhone is locked it cannot ask, and people would not hear you.")
                }
            }
            if !calls.note.isEmpty {
                Section { Text(calls.note).foregroundStyle(.secondary).accessibilityIdentifier("phone-note") }
            }
            Section("People") {
                if let people {
                    let others = people.filter { $0.me != true }
                    if others.isEmpty { Text("Nobody else in your workspace has the phone yet.").foregroundStyle(.secondary) }
                    ForEach(others, id: \.id) { person in
                        PersonRow(person: person) { calls.dial(person.id, name: person.name) }
                            .disabled(calls.call != nil)
                    }
                } else if error == nil { ProgressView() }
            }
            if let error {
                Section { Label(error, systemImage: "exclamationmark.triangle").foregroundStyle(.red) }
            }
            if !history.isEmpty {
                Section("Your calls") { ForEach(history, id: \.id) { CallRow(call: $0) } }
            }
        }
        .navigationTitle("Phone")
        .refreshable { await load() }
        .task(id: calls.ended) {
            // Who is online changes without a word, so ask while this is open.
            while !Task.isCancelled {
                await load()
                try? await Task.sleep(for: .seconds(15))
            }
        }
    }

    private func askForMicrophone() async {
        if microphone == .denied, let settings = URL(string: UIApplication.openSettingsURLString) { openURL(settings) }
        else { _ = await AVAudioApplication.requestRecordPermission() }
        microphone = AVAudioApplication.shared.recordPermission
    }

    private func load() async {
        microphone = AVAudioApplication.shared.recordPermission
        do {
            async let p = app.api.phonePeople()
            async let h = app.api.phoneCalls()
            (people, history) = try await (p, h)
            error = nil
        } catch {
            if !Task.isCancelled { self.error = APIError.from(error).message }
        }
    }
}

private struct PersonRow: View {
    let person: PhonePerson
    let call: () -> Void

    var body: some View {
        HStack(spacing: 12) {
            AgentAvatar(name: person.name, size: 40)
            VStack(alignment: .leading, spacing: 2) {
                Text(person.name)
                Text(person.online ? "Online" : person.reachable == true ? "Can be rung" : "Offline")
                    .font(.caption).foregroundStyle(person.online ? .green : .secondary)
            }
            Spacer()
            Button(action: call) { Image(systemName: "phone.fill") }
                .buttonStyle(.bordered).buttonBorderShape(.circle).tint(.green)
                .accessibilityLabel("Call \(person.name)")
        }
    }
}

private struct CallRow: View {
    let call: PhoneCall

    private var missed: Bool { !call.outgoing && call.status == "missed" }
    private var how: String {
        switch call.status {
        case "missed": call.outgoing ? "No answer" : "Missed"
        case "rejected": call.outgoing ? "Declined" : "You declined"
        case "ringing", "connected": "In progress"
        default:
            if let from = call.answeredAt, let to = call.endedAt {
                Duration.seconds(to.timeIntervalSince(from)).formatted(.time(pattern: .minuteSecond))
            } else { "Ended" }
        }
    }

    var body: some View {
        HStack {
            Image(systemName: call.outgoing ? "phone.arrow.up.right" : "phone.arrow.down.left")
                .foregroundStyle(missed ? .red : .secondary)
            VStack(alignment: .leading, spacing: 2) {
                Text(call.with.name.isEmpty ? "Customer" : call.with.name).foregroundStyle(missed ? .red : .primary)
                Text(call.fromAi ? "\(how) · from the AI Receptionist" : call.ai ? "\(how) · the AI Receptionist answered" : how)
                    .font(.caption).foregroundStyle(.secondary)
            }
            Spacer()
            Text(call.startedAt, format: .relative(presentation: .named)).font(.caption).foregroundStyle(.secondary)
        }
        .accessibilityElement(children: .combine)
    }
}

/// The call itself, over whatever is open. Ringing is on the iPhone's own screen.
struct CallScreen: ViewModifier {
    let calls: CallCenter?

    func body(content: Content) -> some View {
        content.fullScreenCover(isPresented: .init(get: { calls?.call.map { $0.phase != .incoming } ?? false }, set: { _ in })) {
            if let calls { InCallView(calls: calls) }
        }
    }
}

struct InCallView: View {
    let calls: CallCenter

    var body: some View {
        VStack(spacing: 12) {
            Spacer()
            if let call = calls.call {
                AgentAvatar(name: call.name, size: 112)
                Text(call.name).font(.largeTitle.weight(.semibold)).multilineTextAlignment(.center)
                status(call).font(.title3).foregroundStyle(.secondary).accessibilityIdentifier("call-status")
                if call.fromAI { Label("From the AI Receptionist", systemImage: "sparkles").font(.footnote).foregroundStyle(.secondary) }
                Spacer()
                HStack(spacing: 36) {
                    toggle("Mute", call.muted ? "mic.slash.fill" : "mic.fill", on: call.muted) { calls.setMuted(!call.muted) }
                    toggle("Speaker", "speaker.wave.3.fill", on: call.speaker) { calls.setSpeaker(!call.speaker) }
                    Button { calls.end() } label: { round("phone.down.fill", .red, .white) }
                        .accessibilityLabel("End call")
                }
                .padding(.bottom, 48)
            }
        }
        .padding()
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .interactiveDismissDisabled()
    }

    @ViewBuilder private func status(_ call: CallCenter.Call) -> some View {
        switch call.phase {
        case .incoming, .calling: Text("Calling…")
        case .ringing: Text("Ringing…")
        case .connecting: Text("Connecting…")
        case .reconnecting: Text("Reconnecting…")
        case .connected: Text(call.since ?? .now, style: .timer).monospacedDigit()
        }
    }

    private func toggle(_ label: String, _ icon: String, on: Bool, _ action: @escaping () -> Void) -> some View {
        Button(action: action) { round(icon, on ? .primary : Color(.secondarySystemBackground), on ? Color(.systemBackground) : .primary) }
            .accessibilityLabel(label)
            .accessibilityAddTraits(on ? .isSelected : [])
    }

    private func round(_ icon: String, _ back: Color, _ front: Color) -> some View {
        Image(systemName: icon).font(.title2).foregroundStyle(front).frame(width: 72, height: 72).background(back, in: .circle)
    }
}
#endif
