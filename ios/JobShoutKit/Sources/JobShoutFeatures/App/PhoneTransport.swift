import Foundation
import JobShoutAPI
import JobShoutCalls
import JobShoutCore

/// The internet phone's way to the server: a ticket from the API, then a socket.
struct PhoneTransport: CallTransport {
    let environment: AppEnvironment
    let api: PlatformAPI

    func ticket() async throws -> String {
        do { return try await api.phoneTicket() } catch let e as APIError {
            // Off here, not for this person, or signed out.
            if [401, 403, 404].contains(e.status) { throw CallsOff() }
            throw e
        }
    }

    func open(ticket: String) -> any CallSocket { PhoneLine(url: environment.phoneLineURL(ticket: ticket)) }
}
