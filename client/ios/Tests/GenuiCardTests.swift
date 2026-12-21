import UIKit
import XCTest
@testable import Mewla

/// An agent's card (GenuiCard, `mewla.genuiCard`) as it runs in a reply: the guide's first card (GenuiCardFixture,
/// built by this checkout's compiler) drawn in light and dark, read by VoiceOver, its button pressed and its slider
/// moved as VoiceOver does. With MEWLA_TEST_OUT set (TEST_RUNNER_MEWLA_TEST_OUT for xcodebuild), the card is saved
/// there as genui-card-light.png and genui-card-dark.png.
@MainActor
final class GenuiCardTests: XCTestCase {
  private var events: [(name: String, data: Any?)] = []
  private var height: CGFloat = 0

  func testACardDrawsReadsAndAnswersInLightAndDark() throws {
    let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
    let window = UIWindow(windowScene: scene)
    window.frame = CGRect(x: 0, y: 0, width: 390, height: 844)
    window.rootViewController = UIViewController()
    let before = scene.windows.first { $0.isKeyWindow }
    window.makeKeyAndVisible()
    defer {
      window.isHidden = true
      before?.makeKey()
    }
    let root = try XCTUnwrap(window.rootViewController?.view)

    // The row starts at the card's placeholder height (120), as the chat lays it out.
    let card = GenuiCard(emit: { [weak self] in self?.events.append(($0, $1)) }, setSize: { [weak self] in self?.height = $0.height })
    card.view.frame = CGRect(x: 15, y: 60, width: 360, height: 120)
    root.addSubview(card.view)
    card.setProp("scheme", "light")
    card.setProp("params", ["state": [String: Any](), "answered": NSNull()])
    card.setProp("source", GenuiCardFixture.bundle)

    // It says how tall it is once drawn; the row takes that height, as the chat does.
    XCTAssertTrue(waitUntil { self.events.contains { $0.name == "ready" } }, "the card never said its size: \(names())")
    XCTAssertFalse(events.contains { $0.name == "error" }, "the card failed: \(String(describing: events.first { $0.name == "error" }?.data))")
    XCTAssertGreaterThan(height, 300, "the card's height: the chart and the controls under it")
    card.view.frame.size.height = height
    root.layoutIfNeeded()
    RunLoop.main.run(until: Date().addingTimeInterval(0.5))

    // What VoiceOver reads: every text of the card, and its button as a button; the sliders adjust.
    let read = accessible(in: card.view)
    let words = read.map { [$0.accessibilityLabel, $0.accessibilityValue].compactMap { $0 }.joined(separator: " ") }
    for text in ["$26,533 after 20 years", "Rate 5%", "Years 20", "Use this plan"] {
      XCTAssertTrue(words.contains { $0.contains(text) }, "VoiceOver does not read \"\(text)\"; it reads \(words)")
    }
    let button = try XCTUnwrap(read.first { $0.accessibilityLabel == "Use this plan" }, "no element is the button: \(words)")
    XCTAssertTrue(button.accessibilityTraits.contains(.button), "the card's button is not read as a button")
    // The rate and the years adjust (so does the chart, which VoiceOver scrubs).
    let adjustable = read.filter { $0.accessibilityTraits.contains(.adjustable) }
    let rateSlider = try XCTUnwrap(adjustable.first { $0.accessibilityValue == "5" }, "no adjustable rate: \(words)")
    XCTAssertTrue(adjustable.contains { $0.accessibilityValue == "20" }, "no adjustable years: \(words)")

    // Drawn, under the chart too (on the Mac, texts outside the card's first frame were once left blank).
    let light = try snapshot(card.view)
    // Under the chart, where the card's first frame (120 high) did not reach. Its frame, not accessibilityFrame:
    // UIKit computes that one in its accessibility runtime, which loads only with an assistive technology on.
    let buttonView = try XCTUnwrap(button as? UIView, "the button is not a view")
    let buttonRect = buttonView.convert(buttonView.bounds, to: card.view)
    XCTAssertTrue(card.view.bounds.contains(buttonRect), "the button \(buttonRect) is outside the card \(card.view.bounds)")
    XCTAssertGreaterThan(buttonRect.minY, 120, "the button is under the first frame's height")
    XCTAssertGreaterThan(light.spread(in: buttonRect.insetBy(dx: 8, dy: 4)), 60, "the button's label is drawn")
    try keep(light.image, "genui-card-light.png")

    // VoiceOver's swipe up on the rate: the card keeps the new value (genui.state, sent after it settles).
    rateSlider.accessibilityIncrement()
    XCTAssertTrue(waitUntil { ((self.kept()?["rate"] as? NSNumber)?.doubleValue ?? 0) > 5 }, "the moved rate was not kept: \(names())")
    let rate = try XCTUnwrap(kept()?["rate"] as? NSNumber).doubleValue
    XCTAssertGreaterThan(rate, 5)

    // A double tap on the button: the person's answer, its words and what the card adds for the agent.
    XCTAssertTrue(button.accessibilityActivate(), "the button does not take VoiceOver's double tap")
    XCTAssertTrue(waitUntil { self.events.contains { $0.name == "send" } }, "the press was not sent: \(names())")
    let sent = try XCTUnwrap(events.last { $0.name == "send" }?.data as? [String: Any])
    XCTAssertEqual(sent["label"] as? String, "Plan with \(rate.formatted())% for 20 years")
    XCTAssertEqual((sent["context"] as? [String: Any])?["years"] as? NSNumber, 20)

    // The app's dark scheme reaches the running card: the same card, drawn dark.
    card.setProp("scheme", "dark")
    RunLoop.main.run(until: Date().addingTimeInterval(1))
    let dark = try snapshot(card.view)
    // The main action's pill is dark on light and light on dark (the card has no fill of its own: the row's).
    XCTAssertLessThan(light.mean(in: buttonRect), 100, "the light card's button is a dark pill")
    XCTAssertGreaterThan(dark.mean(in: buttonRect), 150, "the dark card's button is a light pill")
    XCTAssertGreaterThan(dark.spread(in: buttonRect.insetBy(dx: 8, dy: 4)), 60, "the button's label is drawn in dark")
    try keep(dark.image, "genui-card-dark.png")
  }

  /// The owner's card put six 150-point tiles in a wrapping row (Each in `flex-row flex-wrap`) and got one column: in their
  /// phone's 331-point card, 299 points inside, two such tiles and the gap need 308. Wrapping works: the guide's tiles
  /// (`grow basis-32`), 130-point tiles and pattern 3's chips (GenuiWrapFixture, client/ui/fixture/cardWrap.tsx) in a card
  /// that wide sit two to a row, the grow tiles filling it, and the chips on one row.
  func testTilesInAWrappingRowSitTwoToARowInAPhonesCard() throws {
    let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
    let window = UIWindow(windowScene: scene)
    window.frame = CGRect(x: 0, y: 0, width: 390, height: 844)
    window.rootViewController = UIViewController()
    let before = scene.windows.first { $0.isKeyWindow }
    window.makeKeyAndVisible()
    defer {
      window.isHidden = true
      before?.makeKey()
    }
    let root = try XCTUnwrap(window.rootViewController?.view)
    let card = GenuiCard(emit: { [weak self] in self?.events.append(($0, $1)) }, setSize: { [weak self] in self?.height = $0.height })
    card.view.frame = CGRect(x: 30, y: 60, width: 331, height: 120)
    root.addSubview(card.view)
    card.setProp("scheme", "light")
    card.setProp("params", ["state": [String: Any](), "answered": NSNull()])
    card.setProp("source", GenuiWrapFixture.bundle)
    XCTAssertTrue(waitUntil { self.events.contains { $0.name == "ready" } }, "the card never said its size: \(names())")
    XCTAssertFalse(events.contains { $0.name == "error" }, "the card failed: \(String(describing: events.first { $0.name == "error" }?.data))")
    card.view.frame.size.height = height
    root.layoutIfNeeded()
    RunLoop.main.run(until: Date().addingTimeInterval(0.5))

    let read = accessible(in: card.view)
    func frame(_ label: String) throws -> CGRect {
      let element = try XCTUnwrap(read.first { $0.accessibilityLabel == label }, "no \"\(label)\": \(read.compactMap(\.accessibilityLabel))")
      let view = try XCTUnwrap(element as? UIView, "\"\(label)\" is not a view")
      return view.convert(view.bounds, to: card.view)
    }
    let tiles = ["Computers 21", "Apps 19", "Accounts 10", "Installs 30", "Stars 20", "Downloads 12k"]
    for kind in ["Grow", "Fixed"] {
      let texts = try tiles.map { try frame("\(kind) \($0)") }
      for (i, text) in texts.enumerated() {
        // Two to a row: the second of a pair beside the first, the next pair under them; all inside the card's padding.
        let first = texts[i - i % 2]
        XCTAssertEqual(text.minY, first.minY, accuracy: 1, "\(kind) \(tiles[i]) is not on its pair's row: \(texts)")
        if i % 2 == 1 { XCTAssertGreaterThan(text.minX, first.minX + 100, "\(kind) \(tiles[i]) is not beside \(tiles[i - 1])") }
        if i >= 2 { XCTAssertGreaterThan(text.minY, texts[i - 2].maxY, "\(kind) \(tiles[i]) is not under \(tiles[i - 2])") }
        XCTAssertGreaterThanOrEqual(text.minX, 16, "\(kind) \(tiles[i]) is outside the card's padding")
        XCTAssertLessThanOrEqual(text.maxX, 331 - 16, "\(kind) \(tiles[i]) is outside the card's padding")
      }
      // The guide's tiles grow: the second column starts past the middle of the card's inside (16 + 299 / 2).
      if kind == "Grow" { XCTAssertGreaterThan(texts[1].minX, 16 + 299 / 2, "the grow tiles do not fill the row: \(texts)") }
    }
    let chips = try ["18:30", "19:00", "19:45"].map { try frame($0) }
    XCTAssertEqual(chips[1].minY, chips[0].minY, accuracy: 1, "the chips are not on one row: \(chips)")
    XCTAssertEqual(chips[2].minY, chips[0].minY, accuracy: 1, "the chips are not on one row: \(chips)")
    XCTAssertGreaterThan(chips[2].minX, chips[1].maxX)
    try keep(try snapshot(card.view).image, "genui-wrap.png")
  }

  /// A card still being written gets a new version while a finger is on it; the version waits behind it and takes its
  /// place when the finger lifts. On the lane phone (12-21) the drag went on after that version had started, and the
  /// swap showed the value from the drag's middle (775 for 800). The person's last move holds in the version shown.
  func testANewVersionTakesWhatTheFingerDidWhileItWaited() throws {
    let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
    let window = UIWindow(windowScene: scene)
    window.frame = CGRect(x: 0, y: 0, width: 390, height: 844)
    window.rootViewController = UIViewController()
    let before = scene.windows.first { $0.isKeyWindow }
    window.makeKeyAndVisible()
    defer {
      window.isHidden = true
      before?.makeKey()
    }
    let root = try XCTUnwrap(window.rootViewController?.view)
    let card = GenuiCard(emit: { [weak self] in self?.events.append(($0, $1)) }, setSize: { [weak self] in self?.height = $0.height })
    card.view.frame = CGRect(x: 15, y: 60, width: 360, height: 120)
    root.addSubview(card.view)
    card.setProp("scheme", "light")
    card.setProp("params", ["state": [String: Any](), "answered": NSNull()])
    card.setProp("source", GenuiCardFixture.bundle)
    XCTAssertTrue(waitUntil { self.events.contains { $0.name == "ready" } }, "the card never said its size: \(names())")
    card.view.frame.size.height = height
    root.layoutIfNeeded()
    RunLoop.main.run(until: Date().addingTimeInterval(0.5))
    // The rate's sliders (one an engine): adjustable, not the years (20) and not the chart (adjustable too, no value).
    let rates = { self.accessible(in: card.view).filter {
      $0.accessibilityTraits.contains(.adjustable) && $0.accessibilityValue != "20" && !($0.accessibilityValue ?? "").isEmpty
    } }
    let rateSlider = try XCTUnwrap(rates().first { $0.accessibilityValue == "5" }, "no adjustable rate")

    // A finger goes down; the next version comes and lays out behind the one shown; the finger moves the rate; it lifts.
    card.touched(true)
    card.setProp("source", GenuiCardFixture.bundle + "\n// the answer, a little further on\n")
    RunLoop.main.run(until: Date().addingTimeInterval(1.5))
    rateSlider.accessibilityIncrement()
    XCTAssertTrue(waitUntil { ((self.kept()?["rate"] as? NSNumber)?.doubleValue ?? 0) > 5 }, "the moved rate was not kept: \(names())")
    XCTAssertTrue(waitUntil { rateSlider.accessibilityValue != "5" }, "the slider did not move")
    let moved = try XCTUnwrap(rateSlider.accessibilityValue)
    card.touched(false)

    // One version left, and it shows the moved rate.
    XCTAssertTrue(waitUntil { rates().count == 1 && rates().first?.accessibilityValue == moved },
                  "the version shown lost the moved rate \(moved): \(rates().map { $0.accessibilityValue ?? "" })")
  }

  private func names() -> [String] { events.map(\.name) }

  private func kept() -> [String: Any]? {
    (events.last { $0.name == "state" }?.data as? [String: Any])?["state"] as? [String: Any]
  }

  private func waitUntil(_ timeout: TimeInterval = 15, _ done: () -> Bool) -> Bool {
    let end = Date().addingTimeInterval(timeout)
    while !done() {
      if Date() > end { return false }
      RunLoop.main.run(until: Date().addingTimeInterval(0.05))
    }
    return true
  }

  /// The elements VoiceOver moves through under `object`, in order.
  private func accessible(in object: Any) -> [NSObject] {
    guard let item = object as? NSObject, !item.accessibilityElementsHidden else { return [] }
    if item.isAccessibilityElement { return [item] }
    if let inside = item.accessibilityElements { return inside.flatMap { accessible(in: $0) } }
    let count = item.accessibilityElementCount()
    if count != NSNotFound, count > 0 { return (0..<count).compactMap { item.accessibilityElement(at: $0) }.flatMap { accessible(in: $0) } }
    guard let view = item as? UIView else { return [] }
    return view.subviews.filter { !$0.isHidden }.flatMap { accessible(in: $0) }
  }

  private func snapshot(_ view: UIView) throws -> Shot {
    let format = UIGraphicsImageRendererFormat()
    format.scale = 1
    let image = UIGraphicsImageRenderer(bounds: view.bounds, format: format).image { _ in
      view.drawHierarchy(in: view.bounds, afterScreenUpdates: true)
    }
    return try XCTUnwrap(Shot(image))
  }

  private func keep(_ image: UIImage, _ name: String) throws {
    if let dir = ProcessInfo.processInfo.environment["MEWLA_TEST_OUT"], let png = image.pngData() {
      try png.write(to: URL(fileURLWithPath: dir).appendingPathComponent(name))
    }
    let attachment = XCTAttachment(image: image)
    attachment.name = name
    attachment.lifetime = .keepAlways
    add(attachment)
  }
}

/// A drawn card's pixels (scale 1: one per point).
private struct Shot {
  let image: UIImage
  let width: Int
  let height: Int
  let data: [UInt8]

  init?(_ image: UIImage) {
    guard let cg = image.cgImage else { return nil }
    let width = cg.width, height = cg.height
    var data = [UInt8](repeating: 0, count: width * height * 4)
    let drawn = data.withUnsafeMutableBytes { bytes -> Bool in
      guard let ctx = CGContext(data: bytes.baseAddress, width: width, height: height, bitsPerComponent: 8, bytesPerRow: width * 4,
                                space: CGColorSpaceCreateDeviceRGB(), bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue) else { return false }
      ctx.draw(cg, in: CGRect(x: 0, y: 0, width: width, height: height))
      return true
    }
    guard drawn else { return nil }
    self.image = image
    self.width = width
    self.height = height
    self.data = data
  }

  func luminance(x: Int, y: Int) -> Int {
    let i = (min(max(y, 0), height - 1) * width + min(max(x, 0), width - 1)) * 4
    return (Int(data[i]) * 299 + Int(data[i + 1]) * 587 + Int(data[i + 2]) * 114) / 1000
  }

  /// The mean luminance in `rect` (transparent pixels count as black).
  func mean(in rect: CGRect) -> Int {
    let area = rect.intersection(CGRect(x: 0, y: 0, width: width, height: height))
    guard !area.isNull, !area.isEmpty else { return 0 }
    var sum = 0, n = 0
    for y in Int(area.minY)..<Int(area.maxY) {
      for x in Int(area.minX)..<Int(area.maxX) {
        sum += luminance(x: x, y: y)
        n += 1
      }
    }
    return n == 0 ? 0 : sum / n
  }

  /// The difference between the lightest and darkest pixel in `rect`: about 0 where nothing is drawn on a fill.
  func spread(in rect: CGRect) -> Int {
    let area = rect.intersection(CGRect(x: 0, y: 0, width: width, height: height))
    guard !area.isNull, !area.isEmpty else { return 0 }
    var low = 255, high = 0
    for y in Int(area.minY)..<Int(area.maxY) {
      for x in Int(area.minX)..<Int(area.maxX) {
        let l = luminance(x: x, y: y)
        low = min(low, l)
        high = max(high, l)
      }
    }
    return high - low
  }
}
