import Foundation

// What CallCenter needs from the outside, so that its rules can be tested
// without a server, a microphone or a phone.

/// The way to the server.
public protocol CallTransport: Sendable {
    /// A ticket for one socket. Throws `CallsOff` if this person has no phone.
    func ticket() async throws -> String
    func open(ticket: String) -> any CallSocket
}

/// The phone is off on this server, or not for this person.
public struct CallsOff: Error { public init() {} }

public protocol CallSocket: AnyObject, Sendable {
    /// Returns once the server has taken the connection.
    func opened() async throws
    /// Ends, or throws, when the connection is gone.
    var messages: AsyncThrowingStream<String, Error> { get }
    func send(_ text: String)
    /// A goodbye ends a call on this line. Without one the server keeps it for
    /// a while, for another line.
    func close(goodbye: Bool)
}

/// The sound between the two phones (WebRTC).
@MainActor public protocol CallMedia: AnyObject {
    var onCandidate: ((Candidate) -> Void)? { get set }
    var onState: ((CallMediaState) -> Void)? { get set }
    func use(_ ice: ICE)
    func offer(restart: Bool) async throws -> SessionDescription
    func answer(_ offer: SessionDescription) async throws -> SessionDescription
    func accept(_ answer: SessionDescription) async throws
    func add(_ candidate: Candidate) async throws
    func mute(_ on: Bool)
    /// Whether the sound goes through a TURN server. Nil if not known.
    func relayed() async -> Bool?
    func close()
}

public enum CallMediaState: Sendable { case connected, disconnected, failed }

@MainActor public protocol CallMediaMaker: AnyObject {
    /// Asks for the microphone if that was not done yet.
    func microphone() async -> Bool
    func make(_ ice: ICE) throws -> any CallMedia
    func speaker(_ on: Bool)
}

public enum CallEnd: Sendable, Equatable {
    case remote, unanswered, elsewhere, failed
}

/// The phone's own call screens (CallKit). Every incoming call is shown there.
@MainActor public protocol SystemCalls: AnyObject {
    /// `refused`: the phone does not show it, as with Do Not Disturb.
    func incoming(_ id: UUID, name: String, refused: @escaping @MainActor () -> Void)
    func outgoing(_ id: UUID, name: String)
    func connecting(_ id: UUID)
    func connected(_ id: UUID)
    /// It ended without this person ending it here.
    func ended(_ id: UUID, _ why: CallEnd)
    /// This person ended it in the app.
    func finish(_ id: UUID)
    func muted(_ id: UUID, _ on: Bool)
}
