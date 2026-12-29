import Foundation

/// What passes between this app and the server about calls. The same as the
/// browser's (web/nextjs/lib/phone/client.ts) and server/internal/phone/hub.go.
public struct PhoneMessage: Codable, Equatable, Sendable {
    public struct Person: Codable, Equatable, Sendable {
        public var id: String
        public var name: String
        public var guest: Bool?
    }

    /// Passes to the other phone or browser as it is.
    public struct Signal: Codable, Equatable, Sendable {
        public var sdp: SessionDescription?
        public var ice: Candidate?
        /// Counts the offers, so an answer to an old one is not taken for a new one's.
        public var n: Int?
        /// Asks the caller, who makes the offers, for another.
        public var again: Bool?

        public init(sdp: SessionDescription? = nil, ice: Candidate? = nil, n: Int? = nil, again: Bool? = nil) {
            self.sdp = sdp
            self.ice = ice
            self.n = n
            self.again = again
        }
    }

    public var type: String
    public var call: String?
    public var to: String?
    public var with: Person?
    public var status: String?
    public var reason: String?
    /// The AI Receptionist is putting this caller through.
    public var ai: Bool?
    public var data: Signal?
    /// For how many seconds the server keeps the call of someone who lost their line.
    public var keep: Int?
    public var ice: ICE?

    public init(type: String, call: String? = nil, to: String? = nil, data: Signal? = nil) {
        self.type = type
        self.call = call
        self.to = to
        self.data = data
    }
}

public struct SessionDescription: Codable, Equatable, Sendable {
    /// "offer" or "answer".
    public var type: String
    public var sdp: String

    public init(type: String, sdp: String) {
        self.type = type
        self.sdp = sdp
    }
}

/// An address at which a phone may be reached, as a browser writes it.
public struct Candidate: Codable, Equatable, Sendable {
    public var candidate: String
    public var sdpMid: String?
    public var sdpMLineIndex: Int32?

    public init(candidate: String, sdpMid: String?, sdpMLineIndex: Int32?) {
        self.candidate = candidate
        self.sdpMid = sdpMid
        self.sdpMLineIndex = sdpMLineIndex
    }
}

/// The STUN and TURN servers of a call.
public struct ICE: Codable, Equatable, Sendable {
    public struct Server: Codable, Equatable, Sendable {
        public var urls: [String]
        public var username: String?
        public var credential: String?
    }

    public var servers: [Server]
    /// Go only through the TURN server.
    public var relay: Bool?

    public init(servers: [Server] = [], relay: Bool? = nil) {
        self.servers = servers
        self.relay = relay
    }
}
