import XCTest

/// The internet phone against a real server, with somebody in a browser who
/// answers the first call and makes the second. Skips unless told where; see
/// CoreLoopUITests, and JOBSHOUT_UITEST_CALL for the name of that somebody.
final class PhoneUITests: XCTestCase {
    func testCallsAndIsCalled() throws {
        let env = ProcessInfo.processInfo.environment
        guard let email = env["JOBSHOUT_UITEST_EMAIL"], let password = env["JOBSHOUT_UITEST_PASSWORD"], let peer = env["JOBSHOUT_UITEST_CALL"] else {
            throw XCTSkip("Set JOBSHOUT_UITEST_CALL, and the settings of CoreLoopUITests, to run against a server.")
        }
        continueAfterFailure = false
        let app = XCUIApplication()
        app.launchEnvironment["JOBSHOUT_ENVIRONMENT"] = "local"
        app.launchEnvironment["JOBSHOUT_LOCAL_PORT"] = env["JOBSHOUT_UITEST_PORT"] ?? "8190"
        app.launch()
        if app.textFields["email"].waitForExistence(timeout: 5) {
            app.textFields["email"].tap()
            app.textFields["email"].typeText(email)
            app.secureTextFields["password"].tap()
            app.secureTextFields["password"].typeText(password)
            app.buttons["submit"].tap()
            // Apple's offer to save the password covers the app.
            let later = app.buttons["Not Now"]
            if later.waitForExistence(timeout: 8) { later.tap() }
        }
        let tab = app.tabBars.buttons["Phone"]
        XCTAssertTrue(tab.waitForExistence(timeout: 20), "the server gives this person the phone")
        tab.tap()
        let call = app.buttons["Call \(peer)"]
        XCTAssertTrue(call.waitForExistence(timeout: 15))
        snapshot(app, "phone")
        call.tap()
        let status = app.staticTexts["call-status"]
        XCTAssertTrue(status.waitForExistence(timeout: 10))
        talking(status)
        app.buttons["Speaker"].tap()
        app.buttons["Mute"].tap()
        XCTAssertTrue(app.buttons["Mute"].isSelected)
        snapshot(app, "in-call")
        app.buttons["Mute"].tap()
        sleep(3)
        app.buttons["End call"].tap()
        XCTAssertTrue(status.waitForNonExistence(timeout: 5))
        XCTAssertTrue(app.staticTexts["Your calls"].waitForExistence(timeout: 10))

        // The simulator's stand-in for the iPhone's own call screen.
        let accept = app.alerts.buttons["Accept"]
        XCTAssertTrue(accept.waitForExistence(timeout: 30))
        snapshot(app, "incoming")
        accept.tap()
        XCTAssertTrue(status.waitForExistence(timeout: 10))
        talking(status)
        XCTAssertTrue(status.waitForNonExistence(timeout: 30), "the other side hangs up")
        snapshot(app, "history")
    }

    /// The timer runs once there is sound.
    private func talking(_ status: XCUIElement) {
        let timer = NSPredicate(format: "label MATCHES %@", "[0-9]+:[0-9]{2}.*")
        XCTAssertEqual(XCTWaiter.wait(for: [expectation(for: timer, evaluatedWith: status)], timeout: 25), .completed, status.label)
    }

    private func snapshot(_ app: XCUIApplication, _ name: String) {
        let attachment = XCTAttachment(screenshot: app.screenshot())
        attachment.name = name
        attachment.lifetime = .keepAlways
        add(attachment)
    }
}
