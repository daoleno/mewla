import Foundation
import NativeShell

/// Starts the app's code (docs/ci-release.md#ota-updates): `loadBundle` runs a newer OTA package when one verifies, else
/// the bundled code. A package on its first run is on trial: when its code fails to load, NSH deletes it and the next
/// launch goes back to the code before it. That next launch is now, once, so the person never sits in front of an empty
/// screen until they close the app. The app is told (`host.params.packageFailed`), and does not fetch that build again
/// (client/core/update/packageUpdate.ts). `restart` starts a package downloaded meanwhile without a cold start: the app
/// asks for it (`update.restart`) when the person does, or when it costs them nothing. Android's twin is OtaLaunch.kt.
@MainActor
final class OtaLaunch {
  /// The launcher renamed the downloaded package to this before it ran it; it is gone once NSH ended the trial.
  private static let trying = "trying.nshpkg"
  /// A downloaded package, for the next launch.
  private static let next = "next.nshpkg"
  /// NSH's trial: healthy 10 s past the first frame.
  private static let trial: TimeInterval = 10

  private let updates: URL
  private let run: ([String: Any]) throws -> Void
  private let now: () -> TimeInterval
  private let later: (@escaping () -> Void) -> Void
  private var trialStartedAt: TimeInterval?
  private var reloaded = false

  /// - Parameters:
  ///   - updates: NSH's directory of downloaded packages.
  ///   - run: starts the app's code with these launch parameters added to the app's own.
  init(
    updates: URL,
    now: @escaping () -> TimeInterval = { ProcessInfo.processInfo.systemUptime },
    later: @escaping (@escaping () -> Void) -> Void = { work in DispatchQueue.main.asyncAfter(deadline: .now() + 0.3) { work() } },
    run: @escaping ([String: Any]) throws -> Void
  ) {
    self.updates = updates
    self.now = now
    self.later = later
    self.run = run
  }

  /// Where NSH keeps the packages of the app in `bundle` (the folder `nsh build` wrote).
  static func updates(bundle: URL) -> URL {
    let app = (try? Data(contentsOf: bundle.appendingPathComponent("app.json"))).flatMap { try? JSONSerialization.jsonObject(with: $0) as? [String: Any] }
    return FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
      .appendingPathComponent("nsh/\(app?["id"] as? String ?? "com.daoleno.mewla")/updates", isDirectory: true)
  }

  func load() throws {
    trialStartedAt = nil
    reloaded = false
    try run([:])
    if onTrial { trialStartedAt = now() }
  }

  /// Why the downloaded package cannot start now, or nil. Not while the running one is on its own trial: the launcher
  /// picks the next package before NSH stops the app, and a trial it finds unfinished then counts as a crash.
  var cannotRestart: String? {
    if onTrial { return "the running package is on trial" }
    return exists(Self.next) ? nil : "no package waits"
  }

  /// Starts the app's code again in this process, as the downloaded package.
  func restart() {
    guard cannotRestart == nil else { return }
    NSLog("Mewla: OTA: starting the downloaded package")
    do { try load() } catch { NSLog("Mewla: cannot load: %@", String(describing: error)) }
  }

  /// Every error the app reports (`NshAppView.onError`): a trial that NSH just ended as failed starts again.
  func onAppError() {
    guard let started = trialStartedAt, !reloaded, now() - started <= Self.trial else { return }
    later { [self] in
      // Gone within the trial: NSH ended it as failed (a healthy one becomes current.nshpkg only after the trial).
      if reloaded || onTrial { return }
      reloaded = true
      NSLog("Mewla: OTA: the package on trial failed to load; starting again on the code before it")
      do { try run(["packageFailed": true]) } catch { NSLog("Mewla: cannot load: %@", String(describing: error)) }
    }
  }

  private var onTrial: Bool { exists(Self.trying) }
  private func exists(_ name: String) -> Bool { FileManager.default.fileExists(atPath: updates.appendingPathComponent(name).path) }
}
