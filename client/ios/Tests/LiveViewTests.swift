import XCTest
@testable import Mewla

/// The live surfaces' rules (Shared/MewlaLiveView.swift), as Android's LiveViewTest checks them.
final class LiveViewTests: XCTestCase {
  private let wire = """
    {"kind":"needs_you","epoch":3,"seq":9,"run_key":"ask:q1","title":"Pricing page","needs_count":2,
     "question":{"id":"q1","kind":"work","work_id":"w-price","text":"14-day or 7-day trial?","choices":["14-day","7-day"]},
     "running":2,"waiting":1,
     "items":[
      {"key":"work:w-price","open":"work","id":"w-price","title":"Pricing page","line":"14-day or 7-day trial?","agent":"claude","needs":"answer"},
      {"key":"session:s9","open":"session","id":"s9","title":"infra","line":"Run git push origin main","agent":"codex","needs":"approve"},
      {"key":"work:w1","open":"session","id":"s1","title":"Quickstart rewrite","line":"Editing docs","agent":"claude","ring":{"stage":"moving","percent":45},"started_at":1700000000000}
     ]}
    """

  private func parse(_ raw: String) throws -> MewlaLiveState { try XCTUnwrap(MewlaLiveState.parse(raw)) }

  func testParsesItemsRingsAndCounts() throws {
    let state = try parse(wire)
    XCTAssertEqual(state.items.count, 3)
    XCTAssertEqual(state.running, 2)
    XCTAssertEqual(state.waiting, 1)
    XCTAssertEqual(try XCTUnwrap(state.items[2].ring).fraction, 0.45, accuracy: 0.001)
    XCTAssertTrue(state.items[0].asks)
    XCTAssertNil(state.items[0].ring)
    XCTAssertEqual(state.question?.workId, "w-price")
  }

  func testAnUnknownRingStageDrawsNoRing() throws {
    let state = try parse(#"{"kind":"running","items":[{"key":"k","open":"work","title":"t","ring":{"stage":"unmeasured"}}]}"#)
    XCTAssertNil(state.items[0].ring)
  }

  func testTheStateRoundTripsAsTheActivityContent() throws {
    let state = try parse(wire)
    let again = try JSONDecoder().decode(MewlaLiveState.self, from: JSONEncoder().encode(state))
    XCTAssertEqual(again, state)
  }

  func testFocusIsTheNewestRequestAndTheHeaderSaysTheCount() throws {
    let state = try parse(wire)
    XCTAssertEqual(MewlaLiveView.focus(state)?.key, "work:w-price")
    XCTAssertEqual(MewlaLiveView.headerWords(state), "2 need you · 2 running")
    XCTAssertEqual(MewlaLiveView.tag(state.items[0]), "Answer")
    XCTAssertEqual(MewlaLiveView.tag(state.items[1]), "Approve")
  }

  func testChoicesAnswerOnlyTheWorkQuestion() throws {
    let state = try parse(wire)
    XCTAssertEqual(MewlaLiveView.choices(state, state.items[0]), ["14-day", "7-day"])
    XCTAssertEqual(MewlaLiveView.choices(state, state.items[1]), [])
    XCTAssertEqual(MewlaLiveView.choices(state, state.items[2]), [])
  }

  func testLinksOpenTheItem() throws {
    let state = try parse(wire)
    // A question opens in Needs you, to answer there; what only runs opens its page.
    XCTAssertEqual(MewlaLiveView.link(state.items[0]).absoluteString, "mewla://sessions?ask=\(state.items[0].key)")
    XCTAssertEqual(MewlaLiveView.link(state.items[2]).absoluteString, "mewla://sessions/s1")
    XCTAssertEqual(MewlaLiveView.link(nil).absoluteString, "mewla://brain")
  }

  func testRunningAndQuietWords() throws {
    let running = try parse(#"{"kind":"running","running":3,"items":[{"key":"a","open":"session","id":"a","title":"A"}]}"#)
    XCTAssertEqual(MewlaLiveView.headerWords(running), "3 running")
    XCTAssertEqual(MewlaLiveView.headerWords(try parse(#"{"kind":"idle","queued":1,"waiting":2}"#)), "1 queued, 2 waiting")
    XCTAssertEqual(MewlaLiveView.headerWords(try parse(#"{"kind":"idle"}"#)), "All quiet")
  }

  func testAnOlderDaemonStillShowsItsQuestionOrItsRun() throws {
    let asking = try parse(#"{"kind":"needs_you","needs_count":1,"title":"Ship","question":{"id":"q","work_id":"w","text":"Ship it?","choices":["Ship"]}}"#)
    let item = try XCTUnwrap(MewlaLiveView.focus(asking))
    XCTAssertEqual(item.title, "Ship")
    XCTAssertEqual(MewlaLiveView.choices(asking, item), ["Ship"])
    let running = try parse(#"{"kind":"running","title":"perpetuo","phase":"releasing","started_at":5}"#)
    XCTAssertEqual(MewlaLiveView.focus(running)?.title, "perpetuo")
    XCTAssertEqual(MewlaLiveView.headerWords(running), "1 running")
    XCTAssertNil(MewlaLiveView.focus(try parse(#"{"kind":"idle"}"#)))
  }

  // 12-03: the pill said one cut name, the header "7 running" over three rows. The summary says what waits for
  // you first, so a cut one still says it.
  func testTheSummaryPutsWhatNeedsYouFirst() throws {
    let state = try parse(#"{"kind":"needs_you","needs_count":1,"running":6,"items":[{"key":"brain","open":"brain","title":"Brain","line":"Ship it?","agent":"brain","needs":"answer"}]}"#)
    XCTAssertEqual(MewlaLiveView.headerWords(state), "1 needs you · 6 running")
  }

  // Time shows only when something is stalled: a moving row's line is its card's, a stalled one says since when.
  func testOnlyAStalledRowShowsATime() throws {
    let zone = try XCTUnwrap(TimeZone(identifier: "Asia/Shanghai"))
    var calendar = Calendar(identifier: .gregorian)
    calendar.timeZone = zone
    let quiet = try XCTUnwrap(calendar.date(from: DateComponents(year: 2026, month: 12, day: 3, hour: 21, minute: 30)))
    let ms = Int64(quiet.timeIntervalSince1970 * 1000)
    let state = try parse("""
      {"kind":"running","running":2,"items":[
       {"key":"work:a","open":"session","id":"a","title":"0G Pay","line":"Permit2 merged","started_at":1},
       {"key":"work:b","open":"session","id":"b","title":"Tests","line":"verifying","started_at":1,"quiet_since":\(ms)}]}
      """)
    let posix = Locale(identifier: "en_GB")
    XCTAssertEqual(MewlaLiveView.line(state.items[0], timeZone: zone, locale: posix), "Permit2 merged")
    XCTAssertFalse(state.items[0].stalled)
    XCTAssertEqual(MewlaLiveView.line(state.items[1], timeZone: zone, locale: posix), "No progress since 21:30")
    let again = try JSONDecoder().decode(MewlaLiveState.self, from: JSONEncoder().encode(state))
    XCTAssertEqual(again.items[1].quietSince, ms)
  }
}
