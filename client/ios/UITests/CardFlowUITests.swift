import XCTest

/// An agent's UI card as a person meets it on the iPhone, against a real daemon (client/scripts/ios-ui-rig.sh: a stub
/// Claude whose Session "Cards" replied with the guide's first card, and which answers each message "Got it: …"):
/// pair with the daemon's link, open the Session the way a person does (Work, All Sessions, the Session), see the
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

    // The Session, as a person opens it: the header's state control (Work), All Sessions, the Session.
    let work = element(in: app, identifier: "state-control")
    XCTAssertTrue(work.waitForExistence(timeout: 60), "no state control in the header\n\(app.debugDescription)")
    tapAtRest(work)
    allowSystemAlerts()
    let allSessions = element(in: app, identifier: "tray-all-sessions")
    XCTAssertTrue(allSessions.waitForExistence(timeout: 30), "no All Sessions in Work\n\(app.debugDescription)")
    tapAtRest(allSessions)
    // By its row: Work, still open under this page, has a row "Cards" of its own.
    let session = element(in: app, identifier: "session-row", labelContaining: "Cards")
    XCTAssertTrue(session.waitForExistence(timeout: 60), "no Session \"Cards\"\n\(app.debugDescription)")
    tapAtRest(session)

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

  /// A message of the person's in Brain's chat, held with a finger (after the pairing above: tests run by name): an
  /// emoji stands on it, Reply takes it above the composer, and the sent message carries it.
  func testThenHoldAMessageInBrainAndAnswerIt() throws {
    guard env["MEWLA_PAIR_LINK"] != nil else { throw XCTSkip("no MEWLA_PAIR_LINK: see the test above") }
    continueAfterFailure = false
    let app = XCUIApplication()
    app.launch()
    let composer = element(in: app, identifier: "composer")
    XCTAssertTrue(composer.waitForExistence(timeout: 60), "no composer in Brain\n\(app.debugDescription)")
    say("Keep the yearly plan first", in: app)
    // In Brain's chat the bubble is inside what can be held, which takes the press.
    let said = element(in: app, identifier: "holdable", labelContaining: "Keep the yearly plan first")
    XCTAssertTrue(said.waitForExistence(timeout: 60), "the message did not show\n\(app.debugDescription)")

    hold(said)
    let thumb = element(in: app, identifier: "hold-emoji-1")
    XCTAssertTrue(thumb.waitForExistence(timeout: 10), "the hold opened no emoji\n\(app.debugDescription)")
    keep(app, as: "hold-menu.png")
    XCTAssertTrue(element(in: app, identifier: "hold-select").waitForExistence(timeout: 5), "no Select text\n\(app.debugDescription)")
    thumb.tap()
    XCTAssertTrue(element(in: app, identifier: "emoji-badge").waitForExistence(timeout: 10), "no emoji on the message\n\(app.debugDescription)")

    hold(said)
    let reply = element(in: app, identifier: "hold-reply")
    XCTAssertTrue(reply.waitForExistence(timeout: 10), "no Reply\n\(app.debugDescription)")
    tapAtRest(reply)
    XCTAssertTrue(element(in: app, identifier: "composer-quote-remove").waitForExistence(timeout: 10), "no quote above the composer\n\(app.debugDescription)")
    keep(app, as: "hold-quote.png")
    say("On the phone too", in: app)
    // One element to VoiceOver, which reads the quote with the words.
    let answered = app.descendants(matching: .any).matching(identifier: "holdable")
      .matching(NSPredicate(format: "label CONTAINS %@ AND label CONTAINS %@", "On the phone too", "Keep the yearly plan first")).firstMatch
    XCTAssertTrue(answered.waitForExistence(timeout: 30), "the sent message has no quote\n\(app.debugDescription)")
    keep(app, as: "hold-answered.png")
  }

  private func say(_ text: String, in app: XCUIApplication) {
    let composer = element(in: app, identifier: "composer")
    // A tap while the page still settles after its launch can take no focus.
    for _ in 0..<4 {
      tapAtRest(composer)
      if app.keyboards.firstMatch.waitForExistence(timeout: 5) { break }
    }
    XCTAssertTrue(app.keyboards.firstMatch.exists, "the composer took no focus\n\(app.debugDescription)")
    composer.typeText(text)
    tapAtRest(element(in: app, identifier: "send"))
  }

  /// A finger resting on it, once it stands still.
  private func hold(_ element: XCUIElement) {
    var last = element.frame
    _ = waitUntil(5) {
      defer { last = element.frame }
      return !last.isEmpty && element.frame == last
    }
    element.press(forDuration: 0.8)
  }

  private func waitUntil(_ seconds: TimeInterval, _ done: () -> Bool) -> Bool {
    let deadline = Date().addingTimeInterval(seconds)
    while !done() {
      if Date() > deadline { return false }
      RunLoop.current.run(until: Date().addingTimeInterval(0.25))
    }
    return true
  }

  private func element(in app: XCUIApplication, identifier: String, labelContaining text: String? = nil) -> XCUIElement {
    let named = app.descendants(matching: .any).matching(identifier: identifier)
    guard let text else { return named.firstMatch }
    return named.matching(NSPredicate(format: "label CONTAINS %@", text)).firstMatch
  }

  /// Taps once the element stands still: Work and its pages slide in, and a tap goes to where the element was read.
  private func tapAtRest(_ element: XCUIElement) {
    var last = element.frame
    _ = waitUntil(5) {
      defer { last = element.frame }
      return !last.isEmpty && element.frame == last
    }
    element.tap()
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
