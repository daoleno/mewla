import XCTest

/// An agent's UI card as a person meets it on the iPhone, against a real daemon (client/scripts/ios-ui-rig.sh: a stub
/// Claude whose Session "Cards" replied with the guide's first card, and which answers each message "Got it: …"):
/// pair with the daemon's link, open the Session the way a person does (Computer, the computer, the Session), see the
/// card's row grow to the size the card reports (setSize), tap its button with a finger, and see the agent go on.
///
/// Run with TEST_RUNNER_MEWLA_PAIR_LINK (the rig's link) and TEST_RUNNER_MEWLA_TEST_OUT (where its pictures go).
final class CardFlowUITests: XCTestCase {
  private let env = ProcessInfo.processInfo.environment

  func testPairOpenTheSessionTapTheCardAndTheAgentGoesOn() throws {
    guard let link = env["MEWLA_PAIR_LINK"], let url = URL(string: link) else {
      throw XCTSkip("no MEWLA_PAIR_LINK: run client/scripts/ios-ui-rig.sh up and pass its link")
    }
    continueAfterFailure = false
    let app = XCUIApplication()
    app.launch()

    // Pair: the daemon's link, then the confirmation a person taps.
    app.open(url)
    let pair = app.buttons["Pair and grant access"]
    XCTAssertTrue(pair.waitForExistence(timeout: 60), "no pairing confirmation\n\(app.debugDescription)")
    pair.tap()
    allowSystemAlerts()
    // A first pairing ends on onboarding's last step.
    let openBrain = app.buttons["Open Brain"]
    if openBrain.waitForExistence(timeout: 30) { openBrain.tap() }
    allowSystemAlerts()

    // The Session, as a person opens it: Computer, the computer that has it working, its Work, the Session.
    let computer = app.buttons["Computer"]
    XCTAssertTrue(computer.waitForExistence(timeout: 60), "no Computer button\n\(app.debugDescription)")
    computer.tap()
    allowSystemAlerts()
    let working = element(in: app, labelContaining: "1 working", timeout: 60)
    XCTAssertTrue(working.waitForExistence(timeout: 60), "the computer shows no Session working\n\(app.debugDescription)")
    working.tap()
    let session = element(in: app, labelContaining: "Cards")
    XCTAssertTrue(session.waitForExistence(timeout: 30), "no Session \"Cards\"\n\(app.debugDescription)")
    session.tap()
    // The row is the Work the Session does; its page opens the Session.
    let openSession = app.buttons["work-workers-row"]
    if openSession.waitForExistence(timeout: 15) { openSession.tap() }

    // The reply: its sentence, the card, the sentence after it. The card's row starts as its title (or the size it
    // last had) and grows to the height the card reports once it runs.
    let before = element(in: app, labelContaining: "Move the rate and the years", timeout: 60)
    let after = element(in: app, labelContaining: "Pick the plan you like")
    XCTAssertTrue(before.waitForExistence(timeout: 60), "no reply in the Session\n\(app.debugDescription)")
    XCTAssertTrue(after.waitForExistence(timeout: 10))
    let gapAtFirst = after.frame.minY - before.frame.maxY
    let button = app.buttons["Use this plan"]
    XCTAssertTrue(button.waitForExistence(timeout: 30), "the card did not show its button\n\(app.debugDescription)")
    var gap = after.frame.minY - before.frame.maxY
    let deadline = Date().addingTimeInterval(10)
    while gap < 300, Date() < deadline {
      RunLoop.current.run(until: Date().addingTimeInterval(0.2))
      gap = after.frame.minY - before.frame.maxY
    }
    // The guide's card (a result, a chart, two sliders, a button) is far taller than the 120 pt a card has before it
    // says its size.
    XCTAssertGreaterThan(gap, 300, "the card's row did not grow to the card (first \(gapAtFirst), now \(gap))")
    XCTAssertGreaterThanOrEqual(gap, gapAtFirst)
    XCTAssertTrue(button.frame.minY > before.frame.maxY && button.frame.maxY < after.frame.minY, "the button is not inside the card's row")
    keep(app, as: "genui-ui-card.png")

    // A finger on the card's button: one more bubble that says its label (never the card's code), and one more answer
    // from the agent. Counted, so a thread that already holds a press proves nothing.
    let bubbles = app.buttons.matching(identifier: "user-message").matching(NSPredicate(format: "label CONTAINS %@", "Plan with 5% for 20 years"))
    let answers = app.descendants(matching: .any).matching(NSPredicate(format: "label == %@", "Got it: Plan with 5% for 20 years"))
    let bubblesBefore = bubbles.count, answersBefore = answers.count
    button.tap()
    XCTAssertTrue(waitUntil(60) { bubbles.count > bubblesBefore }, "no bubble with the card's label\n\(app.debugDescription)")
    XCTAssertTrue(waitUntil(60) { answers.count > answersBefore }, "the agent did not go on\n\(app.debugDescription)")
    XCTAssertEqual(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "mewla-ui-action")).count, 0, "the press showed its block")
    keep(app, as: "genui-ui-continued.png")
  }

  private func waitUntil(_ seconds: TimeInterval, _ done: () -> Bool) -> Bool {
    let deadline = Date().addingTimeInterval(seconds)
    while !done() {
      if Date() > deadline { return false }
      RunLoop.current.run(until: Date().addingTimeInterval(0.25))
    }
    return true
  }

  /// The smallest element whose label holds `text` (a row, a text, a button), never the containers around it: a
  /// container's label joins all of its texts, and a tap on its middle lands on whatever is there. Waits for it.
  private func element(in app: XCUIApplication, labelContaining text: String, timeout: TimeInterval = 30) -> XCUIElement {
    let matches = app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@", text))
    let deadline = Date().addingTimeInterval(timeout)
    repeat {
      let found = matches.allElementsBoundByIndex.filter { $0.exists && !$0.frame.isEmpty }
      if let smallest = found.min(by: { $0.frame.width * $0.frame.height < $1.frame.width * $1.frame.height }) { return smallest }
      RunLoop.current.run(until: Date().addingTimeInterval(0.25))
    } while Date() < deadline
    return matches.firstMatch
  }

  /// A system question the app may raise on its first run (notifications) is answered, so nothing waits on nobody.
  private func allowSystemAlerts() {
    let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
    for _ in 0..<3 {
      let alert = springboard.alerts.firstMatch
      guard alert.waitForExistence(timeout: 2) else { return }
      for label in ["Allow", "Don’t Allow", "Don't Allow", "OK"] where alert.buttons[label].exists {
        alert.buttons[label].tap()
        break
      }
    }
  }

  private func keep(_ app: XCUIApplication, as name: String) {
    let shot = app.screenshot()
    let attachment = XCTAttachment(screenshot: shot)
    attachment.name = name
    attachment.lifetime = .keepAlways
    add(attachment)
    if let out = env["MEWLA_TEST_OUT"] {
      try? FileManager.default.createDirectory(atPath: out, withIntermediateDirectories: true)
      try? shot.pngRepresentation.write(to: URL(fileURLWithPath: out).appendingPathComponent(name))
    }
  }
}
