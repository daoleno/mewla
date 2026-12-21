import CryptoKit
import NativeShell
import UIKit
import UIKit.UIGestureRecognizerSubclass
import WebKit

/// `mewla.genuiCard` (client/ui/chat/genui/contract.ts), as client/android's GenuiCard.kt: an agent's UI card, a TSX
/// module or an answer the computer built (daemon/genui), run in an `NshAppView` of its own inside a chat row. The
/// card's VM gets the limits below and, of what NSH can reach, only the host's `genui.*` functions, which this answers:
/// `genui.size {height}` (the row takes it), `genui.send {label, context}` (the person's press, for the agent),
/// `genui.state {state}` (kept, handed back in `host.params` on the next load and to the next version),
/// `genui.image {query}` (a picture for its words; the app sends pictures as `genui.images`), `genui.html` (an `<Html>`
/// part, drawn here in a web view of its own: `HtmlPart`) and `genui.error {message}`.
///
/// Props: `scheme`, `params` (`{state, answered, images}`, read at load), `answered`, `pictures`, `htmlPage`, `slot` and
/// `source` (the bundle's JS, last). A new `source` is a newer version of a card still being written: it loads behind
/// the one shown, starts from the state the person left, and takes its place once it has laid out, never while a
/// finger is on the card. A row drawn again (the same `slot`) takes its card's engine as the last row left it.
/// Events: `size`, `send`, `state`, `image`, `error`, `ready {ms}`.
final class GenuiCard: NSObject, NshComponent {
  private static let capabilities = #"{"host":["genui.*"]}"#
  private static let placeholder: CGFloat = 120
  private static let parkSeconds: TimeInterval = 3
  /// Cards no row shows, for a moment, by slot.
  private static var parked: [String: Parked] = [:]

  private let holder = UIView()
  var view: UIView { holder }
  private let emit: (String, Any?) -> Void
  private let setSize: (CGSize) -> Void
  private var shown: Engine?
  private var next: Engine?
  private var source: String?
  private var params: [String: Any] = [:]
  private var pictures: Any?
  private var htmlPage = ""
  private var slot = ""
  private var scheme = "light"
  private var sized = false
  private var started = Date()
  private var pending = false
  private var touching = false
  /// The card's state as its engines last told it: a new version starts from it.
  private var kept: [String: Any] = [:]
  private var parts: [String: HtmlPart] = [:]

  convenience init(_ events: NshComponentContext) {
    self.init(emit: { events.emit($0, $1) }, setSize: { events.setSize($0) })
  }

  /// What the component tells the app (events, its height), apart from NSH's context: the tests run a card so.
  init(emit: @escaping (String, Any?) -> Void, setSize: @escaping (CGSize) -> Void) {
    self.emit = emit
    self.setSize = setSize
    super.init()
    holder.clipsToBounds = true
    let watch = TouchWatch { [weak self] down in self?.touched(down) }
    holder.addGestureRecognizer(watch)
  }

  func setProp(_ name: String, _ value: Any?) {
    switch name {
    case "source":
      source = value as? String
    case "params":
      params = value as? [String: Any] ?? [:]
    case "slot":
      slot = value as? String ?? ""
    case "htmlPage":
      htmlPage = value as? String ?? ""
      parts.values.forEach { $0.page(htmlPage) }
      return
    case "pictures":
      pictures = value
      engines.forEach { $0.app.send("genui.images", value) }
      return
    case "scheme":
      scheme = (value as? String) == "dark" ? "dark" : "light"
      engines.forEach {
        $0.app.appearance = scheme == "dark" ? .dark : .light
        $0.app.send("genui.scheme", scheme)
      }
      return
    case "answered":
      engines.forEach { $0.app.send("genui.answered", value) }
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

  private var engines: [Engine] { [shown, next].compactMap { $0 } }

  private func load() {
    guard let js = source else { return }
    let key = String(SHA256.hash(data: Data(js.utf8)).map { String(format: "%02x", $0) }.joined().prefix(24))
    if shown == nil && !slot.isEmpty { adopt() }
    if key == shown?.key || key == next?.key { return }
    if let old = next { drop(old) }
    guard let engine = start(js, key) else { return }
    if shown == nil {
      shown = engine
      started = Date()
      // A frame to lay out in before the card says how tall it is: an engine does not start at no height.
      if !sized { setSize(CGSize(width: 0, height: Self.placeholder)) }
    } else {
      // Behind the one shown, unseen, until it has laid out.
      engine.app.alpha = 0
      next = engine
    }
  }

  private func start(_ js: String, _ key: String) -> Engine? {
    let dir = FileManager.default.temporaryDirectory.appendingPathComponent("genui/\(key)", isDirectory: true)
    let bundle = dir.appendingPathComponent("bundle.js")
    do {
      try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
      if !FileManager.default.fileExists(atPath: bundle.path) { try Data(js.utf8).write(to: bundle) }
      // What the card may declare: the host's genui.* functions and nothing else; the grant below says the same.
      try Data(Self.capabilities.utf8).write(to: dir.appendingPathComponent("capabilities.json"))
    } catch {
      emit("error", ["message": "the card could not be kept: \(error.localizedDescription)"])
      return nil
    }
    let app = NshAppView(frame: holder.bounds)
    app.autoresizingMask = [.flexibleWidth, .flexibleHeight]
    app.limits = NshLimits(memoryMB: 64, loadBudget: 5, callBudget: 1, maxNodes: 20_000)
    try? app.grantCapabilities(Self.capabilities)
    app.appearance = scheme == "dark" ? .dark : .light
    let engine = Engine(key: key, app: app, owner: self)
    engine.from = kept
    // The state the person left: what the app knew when it gave this version, and what the engines told since.
    var input = params
    var state = params["state"] as? [String: Any] ?? [:]
    state.merge(kept) { _, latest in latest }
    input["state"] = state
    if let pictures { input["images"] = pictures }
    app.params = ["scheme": scheme, "params": input]
    holder.insertSubview(app, at: 0)
    do { try app.loadBundle(at: bundle) } catch { emit("error", ["message": "the card could not be loaded: \(error.localizedDescription)"]) }
    return engine
  }

  // What an engine tells the card that holds it now.

  fileprivate func sized(_ engine: Engine, _ height: Double) {
    engine.height = height
    engine.laidOut = true
    if engine === shown { shownSize(height) } else if engine === next { swapSoon() }
  }

  fileprivate func stateOf(_ engine: Engine, _ data: Any?) {
    // Only the version shown speaks for the person: one loading behind it starts from this.
    guard engine === shown, let state = (data as? [String: Any])?["state"] as? [String: Any] else { return }
    kept = state
    emit("state", data)
  }

  fileprivate func said(_ engine: Engine, _ event: String, _ data: Any?) {
    if engine === shown { emit(event, data) }
  }

  fileprivate func asked(_ data: Any?) { emit("image", data) }

  fileprivate func htmlOf(_ engine: Engine, _ data: Any?) {
    guard engine === shown, let data = data as? [String: Any], let id = data["id"] as? String else { return }
    let number = { (key: String) in CGFloat((data[key] as? NSNumber)?.doubleValue ?? 0) }
    let part = parts[id] ?? {
      let made = HtmlPart()
      holder.addSubview(made.web)
      parts[id] = made
      return made
    }()
    part.web.frame = CGRect(x: number("x"), y: number("y"), width: number("width"), height: number("height"))
    holder.bringSubviewToFront(part.web)
    part.page(htmlPage)
    part.html(data["html"] as? String ?? "")
  }

  fileprivate func stopped(_ message: String) { emit("error", ["message": message]) }

  private func shownSize(_ height: Double) {
    setSize(CGSize(width: 0, height: height))
    if !sized {
      sized = true
      emit("ready", ["ms": Int(Date().timeIntervalSince(started) * 1000)])
    }
    emit("size", ["height": height])
  }

  /// A finger on the card (down) or lifted: a new version takes its place only once it is lifted. (The tests hold one so.)
  func touched(_ down: Bool) {
    touching = down
    if !down { DispatchQueue.main.asyncAfter(deadline: .now() + 0.15) { [weak self] in self?.swapNow() } }
  }

  private func swapSoon() {
    if !touching { DispatchQueue.main.async { [weak self] in self?.swapNow() } }
  }

  private func swapNow() {
    guard let incoming = next, incoming.laidOut, !touching else { return }
    if !incoming.again && !NSDictionary(dictionary: incoming.from).isEqual(to: kept) {
      // The person moved the card after this version started (a drag the swap waited for): it starts again from that,
      // once (a card whose own timer moves its state would otherwise start every version again and never show one).
      next = nil
      drop(incoming)
      load()
      next?.again = true
      return
    }
    let outgoing = shown
    next = nil
    shown = incoming
    incoming.app.alpha = 1
    shownSize(incoming.height)
    if let outgoing { drop(outgoing) }
  }

  private func drop(_ engine: Engine) {
    engine.app.removeFromSuperview()
  }

  /// A row drawn again takes its card's engine (and HTML parts) as the last row left it.
  private func adopt() {
    guard let found = Self.parked.removeValue(forKey: slot) else { return }
    guard Date().timeIntervalSince(found.at) < Self.parkSeconds else { return }
    kept = found.kept
    sized = true
    found.engine.owner = self
    found.engine.app.frame = holder.bounds
    holder.insertSubview(found.engine.app, at: 0)
    shown = found.engine
    for (id, part) in found.parts {
      holder.addSubview(part.web)
      parts[id] = part
    }
    if found.engine.height > 0 { shownSize(found.engine.height) }
  }

  /// NSH drops a component's view when its element goes: a card with a slot waits a moment for its row to come back.
  deinit {
    guard let engine = shown, !slot.isEmpty else { return }
    let keep = Parked(engine: engine, parts: parts, kept: kept, at: Date())
    let key = slot
    DispatchQueue.main.async {
      engine.app.removeFromSuperview()
      keep.parts.values.forEach { $0.web.removeFromSuperview() }
      GenuiCard.parked[key] = keep
      DispatchQueue.main.asyncAfter(deadline: .now() + GenuiCard.parkSeconds + 0.1) {
        if GenuiCard.parked[key] === keep { GenuiCard.parked.removeValue(forKey: key) }
      }
    }
  }
}

/// An engine of a card: its view and the digest of the bundle it runs. Its handlers answer whichever card holds it now.
@MainActor
private final class Engine {
  let key: String
  let app: NshAppView
  weak var owner: GenuiCard?
  var height: Double = 0
  var laidOut = false
  /// The card's state this engine started from, and whether it is a version started again for a newer one.
  var from: [String: Any] = [:]
  var again = false

  init(key: String, app: NshAppView, owner: GenuiCard) {
    self.key = key
    self.app = app
    self.owner = owner
    app.onError = { [weak self] message in self?.owner?.stopped(message) }
    app.handle("genui.size") { [weak self] data, reply in
      if let self { self.owner?.sized(self, ((data as? [String: Any])?["height"] as? NSNumber)?.doubleValue ?? 0) }
      reply.resolve(nil)
    }
    app.handle("genui.send") { [weak self] data, reply in
      if let self { self.owner?.said(self, "send", data) }
      reply.resolve(nil)
    }
    app.handle("genui.state") { [weak self] data, reply in
      if let self { self.owner?.stateOf(self, data) }
      reply.resolve(nil)
    }
    app.handle("genui.image") { [weak self] data, reply in
      self?.owner?.asked(data)
      reply.resolve(nil)
    }
    app.handle("genui.html") { [weak self] data, reply in
      if let self { self.owner?.htmlOf(self, data) }
      reply.resolve(nil)
    }
    app.handle("genui.error") { [weak self] data, reply in
      if let self { self.owner?.said(self, "error", ["message": (data as? [String: Any])?["message"] as? String ?? "the card failed"]) }
      reply.resolve(nil)
    }
  }
}

/// Made in a deinit (not on the main actor); only read on the main queue.
private final class Parked {
  let engine: Engine
  let parts: [String: HtmlPart]
  let kept: [String: Any]
  let at: Date

  init(engine: Engine, parts: [String: HtmlPart], kept: [String: Any], at: Date) {
    self.engine = engine
    self.parts = parts
    self.kept = kept
    self.at = at
  }
}

/// Knows when a finger is on the card (a new version waits for it to lift), and never takes a touch from it.
private final class TouchWatch: UIGestureRecognizer, UIGestureRecognizerDelegate {
  private let changed: (Bool) -> Void

  init(_ changed: @escaping (Bool) -> Void) {
    self.changed = changed
    super.init(target: nil, action: nil)
    cancelsTouchesInView = false
    delaysTouchesBegan = false
    delaysTouchesEnded = false
    delegate = self
  }

  override func touchesBegan(_ touches: Set<UITouch>, with event: UIEvent) { changed(true) }
  override func touchesEnded(_ touches: Set<UITouch>, with event: UIEvent) {
    changed(false)
    state = .failed
  }
  override func touchesCancelled(_ touches: Set<UITouch>, with event: UIEvent) {
    changed(false)
    state = .failed
  }
  override func canPrevent(_ preventedGestureRecognizer: UIGestureRecognizer) -> Bool { false }
  override func canBePrevented(by preventingGestureRecognizer: UIGestureRecognizer) -> Bool { false }
  func gestureRecognizer(_ g: UIGestureRecognizer, shouldRecognizeSimultaneouslyWith other: UIGestureRecognizer) -> Bool { true }
}

/// A card's `<Html>` part: a web view of its own showing the app's page (client/core/genui/htmlPage.ts) with the agent's
/// HTML in its sandboxed frame. Its own walls: a data store that keeps nothing, a rule that blocks every load with a
/// network scheme, no navigation past its page, no windows, no script bridge to the app.
@MainActor
final class HtmlPart: NSObject, WKNavigationDelegate, WKUIDelegate {
  private static let mark = "<!--mewla-card-html-->"
  private static var rules: WKContentRuleList?
  private static var waiting: [() -> Void] = []
  private static var compiling = false

  let web: WKWebView
  private var template = ""
  private var shownHTML: String?

  override init() {
    let config = WKWebViewConfiguration()
    config.websiteDataStore = .nonPersistent()
    config.preferences.javaScriptCanOpenWindowsAutomatically = false
    config.allowsInlineMediaPlayback = true
    config.mediaTypesRequiringUserActionForPlayback = .all
    web = WKWebView(frame: .zero, configuration: config)
    super.init()
    web.isOpaque = false
    web.backgroundColor = .clear
    web.scrollView.isScrollEnabled = false
    web.navigationDelegate = self
    web.uiDelegate = self
  }

  /// Blocks every load of a URL with `://` (http, https, ws, wss, ftp…): only the page's own data runs.
  private static func withRules(_ then: @escaping () -> Void) {
    if rules != nil { return then() }
    waiting.append(then)
    if compiling { return }
    compiling = true
    let list = #"[{"trigger":{"url-filter":"^[a-zA-Z][a-zA-Z0-9+.-]*://"},"action":{"type":"block"}}]"#
    WKContentRuleListStore.default().compileContentRuleList(forIdentifier: "mewla-card-html", encodedContentRuleList: list) { compiled, _ in
      DispatchQueue.main.async {
        rules = compiled
        compiling = false
        let run = waiting
        waiting = []
        run.forEach { $0() }
      }
    }
  }

  func page(_ value: String) {
    guard value != template else { return }
    template = value
    if let shownHTML { load(shownHTML) }
  }

  func html(_ text: String) {
    guard text != shownHTML else { return }
    shownHTML = text
    load(text)
  }

  private func load(_ text: String) {
    guard !template.isEmpty else { return }
    let escaped = text.replacingOccurrences(of: "&", with: "&amp;").replacingOccurrences(of: "\"", with: "&quot;")
    let page = template.replacingOccurrences(of: Self.mark, with: escaped)
    Self.withRules { [weak self] in
      guard let self else { return }
      // Without the rule nothing loads: a page that could reach the network is never shown.
      guard let rules = Self.rules else { return }
      self.web.configuration.userContentController.removeAllContentRuleLists()
      self.web.configuration.userContentController.add(rules)
      self.web.loadHTMLString(page, baseURL: nil)
    }
  }

  /// Its own page and its frame's document, nothing else: no link, form, location change or refresh is followed.
  func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction, decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
    let scheme = action.request.url?.scheme ?? "about"
    decisionHandler(scheme == "about" || scheme == "data" ? .allow : .cancel)
  }

  /// No new windows.
  func webView(_ webView: WKWebView, createWebViewWith configuration: WKWebViewConfiguration, for action: WKNavigationAction, windowFeatures: WKWindowFeatures) -> WKWebView? { nil }
}
