import CryptoKit
import NativeShell
import UIKit

/// `mewla.genuiCard` (client/ui/chat/genui/contract.ts), as client/android's GenuiCard.kt: an agent's UI card, a TSX
/// module the computer built (daemon/genui), run in an `NshAppView` of its own inside a chat row. The card's VM gets
/// the limits below and, of what NSH can reach, only the host's `genui.*` functions, which this answers:
/// `genui.size {height}` (the row takes it), `genui.send {label, context}` (the person's press, for the agent),
/// `genui.state {state}` (kept, handed back in `host.params` on the next load) and `genui.error {message}`.
///
/// Props: `scheme` (`light` / `dark`: the app's), `params` (`{state, answered}`, read at load), `answered` (sent on as
/// `genui.answered`) and `source` (the bundle's JS, last). Events: `size`, `send`, `state`, `error`, `ready {ms}`.
final class GenuiCard: NSObject, NshComponent {
  private static let capabilities = #"{"host":["genui.*"]}"#
  private static let placeholder: CGFloat = 120

  private let holder = UIView()
  var view: UIView { holder }
  private let emit: (String, Any?) -> Void
  private let setSize: (CGSize) -> Void
  private var card: NshAppView?
  private var source: String?
  private var params: [String: Any] = [:]
  private var scheme = "light"
  private var loaded: String?
  private var sized = false
  private var started = Date()
  private var pending = false

  convenience init(_ events: NshComponentContext) {
    self.init(emit: { events.emit($0, $1) }, setSize: { events.setSize($0) })
  }

  /// What the component tells the app (events, its height), apart from NSH's context: the tests run a card so.
  init(emit: @escaping (String, Any?) -> Void, setSize: @escaping (CGSize) -> Void) {
    self.emit = emit
    self.setSize = setSize
    super.init()
    holder.clipsToBounds = true
  }

  func setProp(_ name: String, _ value: Any?) {
    switch name {
    case "source":
      source = value as? String
    case "params":
      params = value as? [String: Any] ?? [:]
    case "scheme":
      scheme = (value as? String) == "dark" ? "dark" : "light"
      card?.appearance = scheme == "dark" ? .dark : .light
      card?.send("genui.scheme", scheme)
      return
    case "answered":
      card?.send("genui.answered", value)
      return
    default:
      return
    }
    // Props arrive one by one as the element is made: load once the source is known, after the others of this batch.
    if !pending {
      pending = true
      Task { @MainActor [weak self] in
        self?.pending = false
        self?.load()
      }
    }
  }

  private func load() {
    guard let js = source else { return }
    let key = SHA256.hash(data: Data(js.utf8)).map { String(format: "%02x", $0) }.joined().prefix(24)
    if loaded == String(key) { return }
    loaded = String(key)
    card?.removeFromSuperview()
    card = nil
    let dir = FileManager.default.temporaryDirectory.appendingPathComponent("genui/\(key)", isDirectory: true)
    let bundle = dir.appendingPathComponent("bundle.js")
    do {
      try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
      if !FileManager.default.fileExists(atPath: bundle.path) { try Data(js.utf8).write(to: bundle) }
      // What the card may declare: the host's genui.* functions and nothing else; the grant below says the same.
      try Data(Self.capabilities.utf8).write(to: dir.appendingPathComponent("capabilities.json"))
    } catch {
      return emit("error", ["message": "the card could not be kept: \(error.localizedDescription)"])
    }
    let app = NshAppView(frame: holder.bounds)
    app.autoresizingMask = [.flexibleWidth, .flexibleHeight]
    app.limits = NshLimits(memoryMB: 64, loadBudget: 5, callBudget: 1, maxNodes: 20_000)
    try? app.grantCapabilities(Self.capabilities)
    app.appearance = scheme == "dark" ? .dark : .light
    app.onError = { [emit] message in emit("error", ["message": message]) }
    app.handle("genui.size") { [weak self] data, reply in
      guard let self else { return reply.resolve(nil) }
      let height = ((data as? [String: Any])?["height"] as? NSNumber)?.doubleValue ?? 0
      self.setSize(CGSize(width: 0, height: height))
      if !self.sized {
        self.sized = true
        self.emit("ready", ["ms": Int(Date().timeIntervalSince(self.started) * 1000)])
      }
      self.emit("size", ["height": height])
      reply.resolve(nil)
    }
    app.handle("genui.send") { [emit] data, reply in
      emit("send", data)
      reply.resolve(nil)
    }
    app.handle("genui.state") { [emit] data, reply in
      emit("state", data)
      reply.resolve(nil)
    }
    app.handle("genui.error") { [emit] data, reply in
      emit("error", ["message": (data as? [String: Any])?["message"] as? String ?? "the card failed"])
      reply.resolve(nil)
    }
    app.params = ["scheme": scheme, "params": params]
    holder.addSubview(app)
    card = app
    started = Date()
    // A frame to lay out in before the card says how tall it is: an engine does not start at no height.
    if !sized { setSize(CGSize(width: 0, height: Self.placeholder)) }
    do { try app.loadBundle(at: bundle) } catch { emit("error", ["message": "the card could not be loaded: \(error.localizedDescription)"]) }
  }
}
