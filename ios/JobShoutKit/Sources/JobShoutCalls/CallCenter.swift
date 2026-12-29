import Foundation
import JobShoutCore
import Observation

/// This phone's calls: one at a time. It keeps a line to the server while the
/// app is open or in a call, and during a call the sound to the other side.
///
/// The rules are the browser's (web/nextjs/lib/phone/client.ts). What differs
/// is that an iPhone may be woken by a push for a call before it has a line, so
/// what is to be said is worked out anew whenever a line opens (`sync`).
@MainActor @Observable
public final class CallCenter {
    public enum Phase: Sendable, Equatable {
        case incoming, calling, ringing, connecting, connected, reconnecting
    }

    public struct Call: Sendable, Equatable {
        /// What the phone's own call screen knows it by.
        public let systemID: UUID
        /// The server's id. Empty until it has named a call made here.
        public internal(set) var id: String
        public internal(set) var name: String
        public internal(set) var phase: Phase
        public internal(set) var muted = false
        public internal(set) var speaker = false
        public internal(set) var fromAI = false
        public internal(set) var guest = false
        public internal(set) var since: Date?
        public internal(set) var relayed: Bool?
    }

    public struct Timing: Sendable {
        /// Sound that has not started flowing by then will not.
        public var connect: Duration = .seconds(20)
        /// Between tries to get a broken call going again.
        public var mend: Duration = .seconds(4)
        /// The server stops ringing after 45 seconds at most.
        public var ring: Duration = .seconds(60)
        public var retry: Duration = .seconds(1)
        /// A line that has not opened by then is on its way to nowhere.
        public var open: Duration = .seconds(8)
        public init() {}
    }

    public private(set) var call: Call?
    /// How the last call ended.
    public private(set) var note = ""
    /// Bumped when a call ends, for the history to be read again.
    public private(set) var ended = 0
    public private(set) var online = false

    private let transport: any CallTransport
    private let maker: any CallMediaMaker
    private let system: any SystemCalls
    private let timing: Timing

    private var foreground = false
    private var socket: (any CallSocket)?
    private var line: Task<Void, Never>?
    /// Changes with every line, so that an old one is not listened to.
    private var run = 0
    /// Changes with every call, so late answers to an old one are dropped.
    private var turn = 0

    private var media: (any CallMedia)?
    private var ice = ICE()
    private var keep = 0
    private var waiting: [Candidate] = []
    private var work: Task<Void, Never>?
    private var clock: Task<Void, Never>?
    private var mending: Task<Void, Never>?
    /// Who a call made here is to.
    private var peer = ""
    private var dialled = false
    private var accepting = false
    private var acceptSaid = false
    /// The caller makes the offers.
    private var offers = false
    private var offer = 0
    private var offered: ContinuousClock.Instant?
    /// Calls ended here that the server has not been told of yet.
    private var goodbyes: [(id: String, type: String)] = []

    public init(transport: any CallTransport, maker: any CallMediaMaker, system: any SystemCalls, timing: Timing = Timing()) {
        self.transport = transport
        self.maker = maker
        self.system = system
        self.timing = timing
    }

    // MARK: The line

    /// Whether the app is open and its user has the phone. Closed, calls come by push.
    public func setForeground(_ on: Bool) {
        foreground = on
        if on { connect() } else if !wanted { hangLine() }
    }

    /// Signed out.
    public func stop() {
        foreground = false
        if let call {
            end(note: "")
            system.finish(call.systemID)
        }
        goodbyes = []
        hangLine()
    }

    private var wanted: Bool { foreground || call != nil || !goodbyes.isEmpty }

    private func hangLine() {
        run += 1
        line?.cancel()
        line = nil
        socket?.close(goodbye: true)
        socket = nil
        online = false
    }

    private func connect() {
        guard line == nil else { return }
        run += 1
        let run = run
        line = Task { [weak self] in await self?.keepLine(run) }
        hurry(run)
    }

    /// Starts afresh if the line does not open in time.
    private func hurry(_ run: Int) {
        Task { [weak self, timing] in
            try? await Task.sleep(for: timing.open)
            guard let self, run == self.run, line != nil, !online else { return }
            relink()
        }
    }

    /// The phone has moved to another network. A line over the old one is dead,
    /// often without saying so.
    public func networkChanged() {
        guard line != nil else { return }
        // The server ends a call that still rings elsewhere with its line.
        if let call, dialled, call.phase == .calling || call.phase == .ringing { return }
        relink()
    }

    private func keepLine(_ run: Int) async {
        var wait = timing.retry
        while run == self.run, wanted, !Task.isCancelled {
            do {
                let ticket = try await transport.ticket()
                guard run == self.run else { return }
                let s = transport.open(ticket: ticket)
                socket = s
                try await s.opened()
                guard run == self.run else { return s.close(goodbye: false) }
                online = true
                wait = timing.retry
                sync(fresh: true)
                closeIfDone()
                for try await text in s.messages {
                    guard run == self.run else { return }
                    if let m = try? JSONDecoder().decode(PhoneMessage.self, from: Data(text.utf8)) { hear(m) }
                    guard run == self.run else { return }
                }
            } catch is CallsOff {
                guard run == self.run else { return }
                foreground = false
                goodbyes = []
                if let call { drop(call, .failed, "Calls are not available for your account.") }
                line = nil
                return
            } catch {
                Log.calls.debug("line: \(String(describing: error), privacy: .public)")
            }
            guard run == self.run else { return }
            socket?.close(goodbye: false)
            socket = nil
            online = false
            // The server ends a call made here with its line. One that rings here
            // may still be waiting, and one that is kept can be taken up again.
            if let call, call.phase == .calling || call.phase == .ringing, dialled { drop(call, .failed, Self.why("dropped")) }
            else if let call, media != nil, keep == 0 { drop(call, .failed, Self.why("dropped")) }
            try? await Task.sleep(for: wait)
            wait = min(wait * 2, timing.retry * (call == nil ? 30 : 2))
        }
        if run == self.run { line = nil }
    }

    /// A new line for the call. The old one may be dead without saying so.
    private func relink() {
        run += 1
        line?.cancel()
        line = nil
        socket?.close(goodbye: false)
        socket = nil
        online = false
        connect()
    }

    private func say(_ m: PhoneMessage) {
        guard online, let socket, let b = try? JSONEncoder().encode(m) else { return }
        socket.send(String(decoding: b, as: UTF8.self))
    }

    /// Tells the server where this phone stands. `fresh` is on a new line.
    private func sync(fresh: Bool = false) {
        guard online else { return connect() }
        for g in goodbyes {
            // Hanging up takes being in the call on this line.
            if g.type == "hangup" { say(.init(type: "resume", call: g.id)) }
            say(.init(type: g.type, call: g.id))
        }
        goodbyes = []
        guard let call else { return }
        if call.id.isEmpty {
            if !dialled {
                dialled = true
                say(.init(type: "call", to: peer))
            }
        } else if media != nil {
            if fresh { say(.init(type: "resume", call: call.id)) }
        } else if accepting {
            // Said on a line that was then lost: the server may have heard it.
            if acceptSaid, fresh { say(.init(type: "resume", call: call.id)) }
            if !acceptSaid || fresh { say(.init(type: "accept", call: call.id)) }
            acceptSaid = true
        } else if call.phase == .incoming {
            // Also asks: a call that is over by now is answered with "ended".
            say(.init(type: "ringing", call: call.id))
        }
    }

    private func closeIfDone() {
        if !wanted { hangLine() }
    }

    // MARK: What people do

    public func dial(_ id: String, name: String) {
        guard call == nil else { return }
        turn += 1
        let turn = turn
        note = ""
        peer = id
        call = Call(systemID: UUID(), id: "", name: name, phase: .calling)
        Task {
            let allowed = await maker.microphone()
            guard turn == self.turn, let call else { return }
            guard allowed else { return clear(Self.noMicrophone) }
            system.outgoing(call.systemID, name: call.name)
            sync()
        }
    }

    public func accept() {
        guard let now = call, now.phase == .incoming else { return }
        call?.phase = .connecting
        accepting = true
        let turn = turn
        startClock()
        Task {
            let allowed = await maker.microphone()
            guard turn == self.turn, let call else { return }
            if allowed { sync() } else {
                goodbye(call, "reject")
                system.ended(call.systemID, .failed)
                clear(Self.noMicrophone)
            }
        }
    }

    /// Rejects a call that rings, and ends any other.
    public func end() {
        guard let call else { return }
        end(note: call.phase == .incoming ? "You rejected the call." : "Call ended.")
        system.finish(call.systemID)
    }

    private func end(note: String) {
        guard let call else { return }
        if !call.id.isEmpty {
            // Accepted here, but the server does not know it yet.
            goodbye(call, media == nil && !acceptSaid && (accepting || call.phase == .incoming) ? "reject" : "hangup")
        } else if dialled {
            // The server has not named the call yet: closing the line ends it.
            hangLine()
        }
        clear(note)
    }

    private func goodbye(_ call: Call, _ type: String) {
        if online { say(.init(type: type, call: call.id)) } else { goodbyes.append((call.id, type)) }
    }

    public func setMuted(_ on: Bool) {
        guard let call, call.muted != on else { return }
        self.call?.muted = on
        media?.mute(on)
        system.muted(call.systemID, on)
    }

    public func setSpeaker(_ on: Bool) {
        guard call != nil else { return }
        call?.speaker = on
        maker.speaker(on)
    }

    // MARK: What the phone and the server say

    /// A push woke the app. It is shown as a call whatever happens: iOS stops
    /// waking an app that does not.
    public func pushed(_ id: String, name: String, fromAI: Bool) {
        let id = id.lowercased()
        let systemID = UUID(uuidString: id) ?? UUID()
        if let call, call.id != id {
            system.incoming(systemID, name: name) {}
            system.ended(systemID, .unanswered)
            return
        }
        ring(id, systemID, name: name, fromAI: fromAI, guest: false)
        sync()
    }

    /// Shows a call, also one that is shown already: the phone tells them apart.
    private func ring(_ id: String, _ systemID: UUID, name: String, fromAI: Bool, guest: Bool) {
        let new = call == nil
        if new {
            turn += 1
            note = ""
            call = Call(systemID: systemID, id: id, name: name, phase: .incoming, fromAI: fromAI, guest: guest)
            let turn = turn
            clock?.cancel()
            clock = Task { [weak self, timing] in
                try? await Task.sleep(for: timing.ring)
                guard !Task.isCancelled, let self, turn == self.turn, let call = self.call, call.phase == .incoming else { return }
                self.drop(call, .unanswered, "Missed call from \(call.name).")
            }
        }
        let turn = turn
        system.incoming(systemID, name: name) { [weak self] in
            // Refused a second time, it is only that it is shown already.
            guard new, let self, turn == self.turn, self.call?.phase == .incoming else { return }
            self.end(note: "Missed call from \(name).")
        }
    }

    private func hear(_ m: PhoneMessage) {
        if m.type == "incoming", let id = m.call, let with = m.with {
            if let call, call.id != id { return }
            if call == nil {
                ring(id, UUID(uuidString: id) ?? UUID(), name: with.name, fromAI: m.ai ?? false, guest: with.guest ?? false)
            }
            call?.guest = with.guest ?? false
            if call?.phase == .incoming { say(.init(type: "ringing", call: id)) }
            return
        }
        if m.type == "calling", let id = m.call {
            if call?.phase == .calling, call?.id.isEmpty == true {
                call?.id = id
                if let name = m.with?.name { call?.name = name }
            } else { say(.init(type: "hangup", call: id)) }
            return
        }
        if m.type == "refused" {
            if let call, call.phase == .calling, call.id.isEmpty {
                drop(call, .failed, "The call did not go through: \(m.reason ?? "try again").")
            }
            return
        }
        guard let now = call, let id = m.call, id == now.id else { return }
        let outgoing = now.phase == .calling || now.phase == .ringing
        switch m.type {
        case "ringing":
            if now.phase == .calling { call?.phase = .ringing }
        case "accepted":
            guard media == nil else { return }
            take(m)
            join(outgoing)
        case "resumed":
            take(m)
            if media == nil {
                join(false)
                say(.init(type: "signal", call: id, data: .init(again: true)))
            } else {
                media?.use(ice)
                if now.phase != .connected { renew() }
            }
        case "signal":
            if let data = m.data { next { try await $0.signal(data) } }
        case "ended":
            let missed = now.phase == .incoming && m.reason != "elsewhere"
            drop(now, m.reason == "elsewhere" ? .elsewhere : missed ? .unanswered : .remote,
                 missed ? "Missed call from \(now.name)." : m.status == "rejected" ? "\(now.name) declined the call." : Self.why(m.reason))
        default: break
        }
    }

    static let noMicrophone = "Allow the microphone for JobShout in Settings, then try again."

    static func why(_ reason: String?) -> String {
        switch reason {
        case "no_answer": "Nobody answered."
        case "offline": "They cannot be reached right now."
        case "busy": "They are on another call."
        case "dropped": "Call ended: the connection was lost."
        case "elsewhere": "Answered on another device."
        default: "Call ended."
        }
    }

    // MARK: The other phone

    private func take(_ m: PhoneMessage) {
        ice = m.ice ?? ICE()
        keep = m.keep ?? 0
    }

    private func join(_ offers: Bool) {
        guard let now = call else { return }
        self.offers = offers
        call?.phase = .connecting
        if offers { system.connecting(now.systemID) }
        do {
            let media = try maker.make(ice)
            self.media = media
            media.mute(now.muted)
            let turn = turn
            media.onCandidate = { [weak self] c in
                guard let self, turn == self.turn else { return }
                self.say(.init(type: "signal", call: now.id, data: .init(ice: c)))
            }
            media.onState = { [weak self] s in
                guard let self, turn == self.turn else { return }
                self.changed(s)
            }
        } catch {
            return unreachable()
        }
        startClock()
        if offers { makeOffer(restart: false) }
    }

    private func startClock() {
        clock?.cancel()
        let turn = turn
        clock = Task { [weak self, timing] in
            try? await Task.sleep(for: timing.connect)
            guard !Task.isCancelled, let self, turn == self.turn else { return }
            self.unreachable()
        }
    }

    private func unreachable() {
        guard let call else { return }
        goodbye(call, "hangup")
        drop(call, .failed, "The two phones could not reach each other.")
    }

    private func changed(_ s: CallMediaState) {
        guard let now = call else { return }
        switch s {
        case .connected:
            clock?.cancel()
            mending?.cancel()
            mending = nil
            if now.since == nil {
                call?.since = Date()
                if offers { system.connected(now.systemID) }
            }
            call?.phase = .connected
            let turn = turn
            Task {
                for pause in [0, 3] { // it may settle on a better way just after connecting
                    try? await Task.sleep(for: .seconds(pause))
                    let relayed = await media?.relayed()
                    guard turn == self.turn, self.call?.phase == .connected else { return }
                    self.call?.relayed = relayed ?? nil
                }
            }
        case .disconnected, .failed:
            if now.since != nil, keep > 0 { mend() } else if s == .failed { unreachable() }
        }
    }

    /// The sound has stopped. Tries again until the server gives the call up.
    private func mend() {
        guard mending == nil else { return }
        call?.phase = .reconnecting
        call?.relayed = nil
        let turn = turn
        mending = Task { [weak self, timing, keep] in
            let until = ContinuousClock.now + .seconds(keep)
            var tries = 0
            while let self, turn == self.turn, !Task.isCancelled {
                if ContinuousClock.now > until {
                    guard let call = self.call else { return }
                    self.goodbye(call, "hangup")
                    self.drop(call, .failed, Self.why("dropped"))
                    return
                }
                // Every other time over a new line: the old one may be dead too.
                if tries % 2 == 1 { self.relink() } else { self.renew() }
                tries += 1
                try? await Task.sleep(for: timing.mend)
            }
        }
    }

    /// Looks for a way to the other phone afresh, as after changing networks.
    private func renew() {
        guard let call else { return }
        if offers { makeOffer(restart: true) } else { say(.init(type: "signal", call: call.id, data: .init(again: true))) }
    }

    private func makeOffer(restart: Bool) {
        offered = .now
        next { me in
            guard let media = me.media, let call = me.call else { return }
            let sdp = try await media.offer(restart: restart)
            guard me.media === media else { return }
            me.offer += 1
            me.say(.init(type: "signal", call: call.id, data: .init(sdp: sdp, n: me.offer)))
        }
    }

    private func signal(_ data: PhoneMessage.Signal) async throws {
        guard let media, let call else { return }
        if data.again == true {
            // Both sides notice a break: one new offer is enough.
            if offers, offered.map({ ContinuousClock.now - $0 > timing.mend / 2 }) ?? true { makeOffer(restart: true) }
            return
        }
        if let c = data.ice {
            if c.candidate.isEmpty { return }
            if described { try await media.add(c) } else { waiting.append(c) }
            return
        }
        guard let sdp = data.sdp else { return }
        if sdp.type == "answer" {
            if let n = data.n, n != offer { return }
            try await media.accept(sdp)
            try await flush(media)
        } else {
            let answer = try await media.answer(sdp)
            guard self.media === media else { return }
            say(.init(type: "signal", call: call.id, data: .init(sdp: answer, n: data.n)))
            try await flush(media)
        }
    }

    /// Whether the other side's offer or answer is in, without which its
    /// addresses mean nothing.
    private var described = false

    private func flush(_ media: any CallMedia) async throws {
        described = true
        let all = waiting
        waiting = []
        for c in all { try await media.add(c) }
    }

    /// One step at a time: an address must not overtake the offer it is for.
    private func next(_ step: @escaping @MainActor (CallCenter) async throws -> Void) {
        let turn = turn
        let before = work
        work = Task { [weak self] in
            await before?.value
            guard let self, turn == self.turn else { return }
            // A step that fails leaves the call to `timing.connect`.
            do { try await step(self) } catch {
                Log.calls.notice("connecting: \(String(describing: error), privacy: .public)")
            }
        }
    }

    // MARK: The end

    /// The call ended without this person ending it here.
    private func drop(_ call: Call, _ why: CallEnd, _ note: String) {
        system.ended(call.systemID, why)
        clear(note)
    }

    private func clear(_ note: String) {
        turn += 1
        clock?.cancel()
        mending?.cancel()
        mending = nil
        work = nil
        media?.onState = nil
        media?.onCandidate = nil
        media?.close()
        media = nil
        waiting = []
        described = false
        ice = ICE()
        keep = 0
        peer = ""
        dialled = false
        accepting = false
        acceptSaid = false
        offers = false
        offer = 0
        offered = nil
        call = nil
        self.note = note
        ended += 1
        if online { closeIfDone() } else if wanted { connect() }
    }
}
