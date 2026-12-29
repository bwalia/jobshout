import Foundation
@testable import JobShoutCalls
import Testing

private final class FakeSocket: CallSocket, @unchecked Sendable {
    let messages: AsyncThrowingStream<String, Error>
    let out: AsyncThrowingStream<String, Error>.Continuation
    private let lock = NSLock()
    private var _said: [PhoneMessage] = []
    private var _closed: Bool?
    var said: [PhoneMessage] { lock.withLock { _said } }
    /// Whether it was closed with a goodbye. Nil while open.
    var closed: Bool? { lock.withLock { _closed } }

    init() { (messages, out) = AsyncThrowingStream.makeStream() }
    func opened() async throws {}
    func send(_ text: String) {
        let m = try! JSONDecoder().decode(PhoneMessage.self, from: Data(text.utf8))
        lock.withLock { _said.append(m) }
    }
    func close(goodbye: Bool) {
        lock.withLock { if _closed == nil { _closed = goodbye } }
        out.finish()
    }
    func hears(_ json: String) { out.yield(json) }
    func lose() { out.finish(throwing: URLError(.networkConnectionLost)) }
}

private final class FakeServer: CallTransport, @unchecked Sendable {
    private let lock = NSLock()
    private var _sockets: [FakeSocket] = []
    private var _off = false, _up = true, _stuck = false
    var sockets: [FakeSocket] { lock.withLock { _sockets } }
    var last: FakeSocket { sockets.last! }
    var off: Bool { get { lock.withLock { _off } } set { lock.withLock { _off = newValue } } }
    var up: Bool { get { lock.withLock { _up } } set { lock.withLock { _up = newValue } } }

    /// Takes the question and never answers.
    var stuck: Bool { get { lock.withLock { _stuck } } set { lock.withLock { _stuck = newValue } } }

    func ticket() async throws -> String {
        if stuck { try await Task.sleep(for: .seconds(60)) }
        if off { throw CallsOff() }
        if !up { throw URLError(.notConnectedToInternet) }
        return "t"
    }
    func open(ticket: String) -> any CallSocket {
        let s = FakeSocket()
        lock.withLock { _sockets.append(s) }
        return s
    }
}

@MainActor private final class FakeMedia: CallMedia {
    var onCandidate: ((Candidate) -> Void)?
    var onState: ((CallMediaState) -> Void)?
    var log: [String] = []
    var ice: ICE
    init(_ ice: ICE) { self.ice = ice }
    func use(_ ice: ICE) { self.ice = ice; log.append("ice") }
    func offer(restart: Bool) async throws -> SessionDescription {
        log.append(restart ? "restart" : "offer")
        return .init(type: "offer", sdp: "mine")
    }
    func answer(_ offer: SessionDescription) async throws -> SessionDescription {
        await Task.yield() // as the real one, it takes a moment
        log.append("answer \(offer.sdp)")
        return .init(type: "answer", sdp: "mine")
    }
    func accept(_ answer: SessionDescription) async throws { await Task.yield(); log.append("accept \(answer.sdp)") }
    func add(_ candidate: Candidate) async throws { log.append("add \(candidate.candidate)") }
    func mute(_ on: Bool) { log.append("mute \(on)") }
    func relayed() async -> Bool? { true }
    func close() { log.append("close") }
}

@MainActor private final class FakePhone: CallMediaMaker, SystemCalls {
    var allowed = true, refuses = false
    var media: [FakeMedia] = []
    var log: [String] = []
    func microphone() async -> Bool { allowed }
    func make(_ ice: ICE) throws -> any CallMedia { media.append(FakeMedia(ice)); return media.last! }
    func speaker(_ on: Bool) { log.append("speaker \(on)") }
    func incoming(_ id: UUID, name: String, refused: @escaping @MainActor () -> Void) {
        log.append("incoming \(name)")
        if refuses { refused() }
    }
    func outgoing(_ id: UUID, name: String) { log.append("outgoing \(name)") }
    func connecting(_ id: UUID) { log.append("connecting") }
    func connected(_ id: UUID) { log.append("connected") }
    func ended(_ id: UUID, _ why: CallEnd) { log.append("ended \(why)") }
    func finish(_ id: UUID) { log.append("finish") }
    func muted(_ id: UUID, _ on: Bool) { log.append("muted \(on)") }
}

@MainActor @Suite struct CallCenterTests {
    static let id = "0b5f1c1e-6d1f-4f0c-9a57-1c2d3e4f5a6b"
    private let server = FakeServer()
    private let phone = FakePhone()
    private let center: CallCenter

    init() {
        var t = CallCenter.Timing()
        t.connect = .milliseconds(400)
        t.mend = .milliseconds(40)
        t.ring = .milliseconds(400)
        t.retry = .milliseconds(5)
        t.open = .milliseconds(100)
        center = CallCenter(transport: server, maker: phone, system: phone, timing: t)
    }

    private func until(_ what: String, _ ok: () -> Bool, at: SourceLocation = #_sourceLocation) async throws {
        for _ in 0..<600 {
            if ok() { return }
            try await Task.sleep(for: .milliseconds(5))
        }
        Issue.record("never: \(what); said \(server.sockets.map { $0.said.map(\.type) }), phone \(phone.log)", sourceLocation: at)
        throw CancellationError()
    }

    private func line() async throws -> FakeSocket {
        try await until("a line") { center.online }
        return server.last
    }

    private func said(_ s: FakeSocket, _ type: String, count: Int = 1, at: SourceLocation = #_sourceLocation) async throws -> PhoneMessage {
        try await until("said \(type)", { s.said.filter { $0.type == type }.count >= count }, at: at)
        return s.said.last { $0.type == type }!
    }

    private func m(_ type: String, _ more: String = "") -> String { #"{"type":"\#(type)","call":"\#(Self.id)"\#(more)}"# }
    private let ice = #","keep":30,"ice":{"servers":[{"urls":["stun:s"]},{"urls":["turn:t"],"username":"u","credential":"c"}]}"#

    /// Woken by a push, answered, and talking.
    private func talking(keep: Bool = true) async throws -> FakeSocket {
        center.pushed(Self.id, name: "Ben", fromAI: false)
        center.accept()
        let s = try await line()
        _ = try await said(s, "accept")
        s.hears(m("accepted", keep ? ice : ""))
        s.hears(m("signal", #","data":{"sdp":{"type":"offer","sdp":"theirs"},"n":1}"#))
        _ = try await said(s, "signal")
        phone.media[0].onState?(.connected)
        #expect(center.call?.phase == .connected)
        return s
    }

    @Test func callsSomeone() async throws {
        center.setForeground(true)
        let s = try await line()
        center.dial("ben-id", name: "Ben")
        #expect(try await said(s, "call").to == "ben-id")
        s.hears(m("calling", #","with":{"id":"ben-id","name":"Ben Caller"}"#))
        s.hears(m("ringing"))
        try await until("ringing") { center.call?.phase == .ringing }
        #expect(center.call?.name == "Ben Caller")
        s.hears(m("accepted", ice))
        let offer = try await said(s, "signal")
        #expect(offer.data?.sdp?.sdp == "mine" && offer.data?.n == 1)
        #expect(phone.media[0].ice.servers.count == 2 && phone.media[0].ice.servers[1].credential == "c")
        // An address that comes before the answer waits for it; an old answer is not taken.
        s.hears(m("signal", #","data":{"ice":{"candidate":"early","sdpMid":"0","sdpMLineIndex":0,"usernameFragment":"x"}}"#))
        s.hears(m("signal", #","data":{"sdp":{"type":"answer","sdp":"old"},"n":7}"#))
        s.hears(m("signal", #","data":{"sdp":{"type":"answer","sdp":"theirs"},"n":1}"#))
        s.hears(m("signal", #","data":{"ice":{"candidate":""}}"#))
        s.hears(m("signal", #","data":{"ice":{"candidate":"late"}}"#))
        try await until("late") { phone.media[0].log.last == "add late" }
        #expect(phone.media[0].log == ["mute false", "offer", "accept theirs", "add early", "add late"])
        phone.media[0].onCandidate?(.init(candidate: "here", sdpMid: "0", sdpMLineIndex: 0))
        #expect(try await said(s, "signal", count: 2).data?.ice?.candidate == "here")
        phone.media[0].onState?(.connected)
        #expect(center.call?.since != nil)
        try await until("the route") { center.call?.relayed == true }

        center.setMuted(true)
        center.setMuted(true) // the phone's screen echoes it
        #expect(phone.media[0].log.last == "mute true" && phone.log.filter { $0 == "muted true" }.count == 1)
        center.end()
        _ = try await said(s, "hangup")
        #expect(center.call == nil && phone.media[0].log.last == "close")
        #expect(phone.log == ["outgoing Ben", "connecting", "connected", "muted true", "finish"])
        #expect(s.closed == nil, "the line stays while the app is open")
        center.setForeground(false)
        #expect(s.closed == true, "closed, the server must push")
    }

    @Test func wokenAnsweredAndHungUp() async throws {
        let s = try await talking()
        #expect(s.said.map(\.type) == ["accept", "signal"])
        #expect(s.said[1].data?.sdp?.type == "answer" && s.said[1].data?.n == 1)
        center.setForeground(true)
        center.setForeground(false)
        #expect(s.closed == nil, "a call goes on with the phone locked")
        s.hears(m("ended", #","status":"ended","reason":"hung_up""#))
        try await until("over") { center.call == nil }
        #expect(phone.log == ["incoming Ben", "ended remote"])
        try await until("line closed") { s.closed == true }
    }

    @Test func wokenTooLate() async throws {
        center.pushed(Self.id.uppercased(), name: "Ben", fromAI: true)
        #expect(phone.log == ["incoming Ben"], "shown at once, whatever the server says later")
        let s = try await line()
        #expect(try await said(s, "ringing").call == Self.id)
        s.hears(m("ended", #","status":"missed","reason":"cancelled""#))
        try await until("over") { center.call == nil }
        #expect(phone.log.last == "ended unanswered" && center.note == "Missed call from Ben.")
    }

    @Test func pushAndLineTellOfOneCall() async throws {
        center.setForeground(true)
        let s = try await line()
        s.hears(m("incoming", #","with":{"id":"0","name":"Cara","guest":true},"ai":true"#))
        try await until("rings") { center.call != nil }
        let systemID = center.call?.systemID
        center.pushed(Self.id, name: "Cara", fromAI: true)
        #expect(center.call?.systemID == systemID && center.call?.guest == true && center.call?.fromAI == true)
        #expect(phone.log == ["incoming Cara", "incoming Cara"], "a push must always be shown")
        s.hears(m("ended", #","status":"ended","reason":"elsewhere""#))
        try await until("over") { center.call == nil }
        #expect(phone.log.last == "ended elsewhere")
    }

    @Test func anotherCallWhileTalking() async throws {
        _ = try await talking()
        center.pushed(UUID().uuidString, name: "Dan", fromAI: false)
        #expect(center.call?.id == Self.id)
        #expect(phone.log == ["incoming Ben", "incoming Dan", "ended unanswered"])
    }

    @Test func rejectedBeforeThereIsALine() async throws {
        server.up = false
        center.pushed(Self.id, name: "Ben", fromAI: false)
        center.end()
        #expect(center.call == nil && phone.log.last == "finish")
        server.up = true
        try await until("a line") { server.sockets.first?.closed != nil }
        #expect(server.sockets[0].said == [.init(type: "reject", call: Self.id)])
        #expect(server.sockets[0].closed == true, "nothing left to say")
    }

    @Test func doNotDisturb() async throws {
        phone.refuses = true
        center.pushed(Self.id, name: "Ben", fromAI: false)
        #expect(center.call == nil)
        try await until("told") { server.sockets.first?.said.first?.type == "reject" }
    }

    @Test func lineLostWhileTalking() async throws {
        let first = try await talking()
        server.up = false
        first.lose()
        try await until("offline") { !center.online }
        #expect(center.call?.phase == .connected, "the sound does not need the line")
        server.up = true
        try await until("a new line") { server.sockets.count == 2 }
        _ = try await said(server.last, "resume")
        server.last.hears(m("resumed", ice))
        try await until("taken up") { phone.media[0].log.contains("ice") }
        // Hung up here while the line is down: the server hears of it later.
        server.up = false
        server.last.lose()
        try await until("offline") { !center.online }
        center.end()
        server.up = true
        try await until("said goodbye") { server.last.said.map(\.type) == ["resume", "hangup"] }
    }

    @Test func newNetwork() async throws {
        let s = try await talking()
        center.networkChanged()
        try await until("a new line") { server.sockets.count == 2 && center.online }
        #expect(s.closed == false, "a goodbye would end the call")
        #expect(server.last.said.first?.type == "resume" && center.call?.phase == .connected)
        // Hung up while the way to the server is a dead end.
        server.stuck = true
        center.networkChanged()
        center.end()
        try await Task.sleep(for: .milliseconds(20))
        server.stuck = false
        try await until("said goodbye") { server.last.said.map(\.type) == ["resume", "hangup"] }
    }

    @Test func lineLostWithoutKeeping() async throws {
        let s = try await talking(keep: false)
        s.lose()
        try await until("over") { center.call == nil }
        #expect(phone.log.last == "ended failed" && center.note.contains("connection was lost"))
    }

    @Test func changesNetwork() async throws {
        let s = try await talking()
        phone.media[0].onState?(.disconnected)
        #expect(center.call?.phase == .reconnecting)
        try await until("asks for a new offer") { s.said.last?.data?.again == true }
        try await until("a new line") { server.sockets.count > 1 }
        #expect(s.closed == false, "a goodbye would end the call")
        _ = try await said(server.last, "resume")
        phone.media[0].onState?(.connected)
        #expect(center.call?.phase == .connected)
        let n = server.sockets.count
        try await Task.sleep(for: .milliseconds(150))
        #expect(server.sockets.count == n, "stopped trying")
    }

    @Test func callerMakesANewOffer() async throws {
        center.setForeground(true)
        let s = try await line()
        center.dial("b", name: "Ben")
        _ = try await said(s, "call")
        s.hears(m("calling"))
        s.hears(m("accepted", ice))
        _ = try await said(s, "signal")
        phone.media[0].onState?(.connected)
        try await Task.sleep(for: .milliseconds(60))
        s.hears(m("signal", #","data":{"again":true}"#))
        s.hears(m("signal", #","data":{"again":true}"#))
        #expect(try await said(s, "signal", count: 2).data?.n == 2)
        try await Task.sleep(for: .milliseconds(15))
        #expect(phone.media[0].log.filter { $0 == "restart" }.count == 1, "one is enough")
    }

    @Test func givesUpOnABrokenCall() async throws {
        center.pushed(Self.id, name: "Ben", fromAI: false)
        center.accept()
        let s = try await line()
        _ = try await said(s, "accept")
        s.hears(m("accepted", #","keep":1"#))
        try await until("sound") { !phone.media.isEmpty }
        phone.media[0].onState?(.connected)
        phone.media[0].onState?(.disconnected)
        try await until("over") { center.call == nil }
        #expect(phone.log.last == "ended failed")
    }

    @Test func acceptLostOnTheWay() async throws {
        center.pushed(Self.id, name: "Ben", fromAI: false)
        center.accept()
        let first = try await line()
        _ = try await said(first, "accept")
        first.lose()
        try await until("a new line") { server.sockets.count == 2 }
        _ = try await said(server.last, "accept")
        #expect(server.last.said.map(\.type) == ["resume", "accept"])
        server.last.hears(m("resumed", ice)) // it had heard it
        #expect(try await said(server.last, "signal").data?.again == true, "the offer was missed")
    }

    @Test func neverConnects() async throws {
        center.setForeground(true)
        let s = try await line()
        center.dial("b", name: "Ben")
        _ = try await said(s, "call")
        s.hears(m("calling"))
        s.hears(m("accepted"))
        _ = try await said(s, "hangup")
        #expect(center.call == nil && center.note.contains("could not reach each other"))
    }

    @Test func ringsOut() async throws {
        server.up = false
        center.pushed(Self.id, name: "Ben", fromAI: false)
        try await until("over") { center.call == nil }
        #expect(phone.log.last == "ended unanswered")
    }

    @Test func givesUpBeforeTheServerNamesTheCall() async throws {
        center.setForeground(true)
        let s = try await line()
        center.dial("b", name: "Ben")
        _ = try await said(s, "call")
        center.end()
        #expect(s.closed == true, "ends it: there is no id to hang up")
        try await until("back") { server.sockets.count == 2 && center.online }
        #expect(center.call == nil)
    }

    @Test func refusedByTheServer() async throws {
        center.setForeground(true)
        let s = try await line()
        center.dial("b", name: "Ben")
        _ = try await said(s, "call")
        s.hears(#"{"type":"refused","reason":"they cannot be called"}"#)
        try await until("over") { center.call == nil }
        #expect(center.note.contains("they cannot be called"))
    }

    @Test func noMicrophone() async throws {
        phone.allowed = false
        center.setForeground(true)
        let s = try await line()
        center.dial("b", name: "Ben")
        try await until("over") { center.call == nil }
        #expect(s.said.isEmpty && phone.log.isEmpty && center.note.contains("microphone"))
        center.pushed(Self.id, name: "Ben", fromAI: false)
        center.accept()
        _ = try await said(s, "reject")
        #expect(phone.log.last == "ended failed")
    }

    @Test func off() async throws {
        server.off = true
        center.setForeground(true)
        try await Task.sleep(for: .milliseconds(50))
        #expect(!center.online && server.sockets.isEmpty)
        center.pushed(Self.id, name: "Ben", fromAI: false)
        try await until("over") { center.call == nil }
        #expect(phone.log == ["incoming Ben", "ended failed"])
    }

    @Test func signedOut() async throws {
        let s = try await talking()
        center.stop()
        #expect(center.call == nil && phone.log.last == "finish" && s.said.last?.type == "hangup" && s.closed == true)
    }
}
