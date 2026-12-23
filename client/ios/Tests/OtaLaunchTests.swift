import XCTest
@testable import Mewla

/// A package whose code fails to load goes back to the code before it in the same run, once, and the app is told.
@MainActor
final class OtaLaunchTests: XCTestCase {
  private var updates: URL!
  private var trying: URL { updates.appendingPathComponent("trying.nshpkg") }
  private var clock: TimeInterval = 100
  private var waiting: [() -> Void] = []
  private var runs: [[String: Any]] = []

  override func setUp() async throws {
    updates = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString, isDirectory: true)
    try FileManager.default.createDirectory(at: updates, withIntermediateDirectories: true)
  }

  override func tearDown() async throws { try FileManager.default.removeItem(at: updates) }

  /// A started app; `onTrial`: the launcher found a new package and put it on trial.
  private func started(onTrial: Bool) throws -> OtaLaunch {
    let launch = OtaLaunch(updates: updates, now: { self.clock }, later: { self.waiting.append($0) }, run: { params in
      if self.runs.isEmpty, onTrial { try Data().write(to: self.trying) }
      self.runs.append(params)
    })
    try launch.load()
    return launch
  }

  private func settle() {
    let due = waiting
    waiting = []
    due.forEach { $0() }
  }

  func testAFailedTrialStartsTheCodeBeforeItOnce() throws {
    let launch = try started(onTrial: true)
    try FileManager.default.removeItem(at: trying) // NSH ends the trial, then reports the error.
    launch.onAppError()
    launch.onAppError()
    settle()
    XCTAssertEqual(runs.count, 2)
    XCTAssertNil(runs[0]["packageFailed"])
    XCTAssertEqual(runs[1]["packageFailed"] as? Bool, true)
    launch.onAppError()
    settle()
    XCTAssertEqual(runs.count, 2)
  }

  func testAnErrorThatDoesNotEndTheTrialChangesNothing() throws {
    let launch = try started(onTrial: true)
    launch.onAppError()
    settle()
    XCTAssertEqual(runs.count, 1)
  }

  func testAnErrorAfterTheTrialChangesNothing() throws {
    let launch = try started(onTrial: true)
    try FileManager.default.removeItem(at: trying) // Healthy: NSH installed it.
    clock += 11
    launch.onAppError()
    settle()
    XCTAssertEqual(runs.count, 1)
  }

  func testTheAppsOwnCodeIsNotStartedAgain() throws {
    let launch = try started(onTrial: false)
    launch.onAppError()
    settle()
    XCTAssertEqual(runs.count, 1)
  }

  func testThePackagesAreWhereNshKeepsThem() throws {
    let bundle = try XCTUnwrap(Bundle.main.url(forResource: "bundle", withExtension: "nshc", subdirectory: "nsh"))
    let path = OtaLaunch.updates(bundle: bundle.deletingLastPathComponent()).path
    XCTAssertTrue(path.hasSuffix("/Library/Application Support/nsh/com.daoleno.mewla/updates"), path)
  }
}
