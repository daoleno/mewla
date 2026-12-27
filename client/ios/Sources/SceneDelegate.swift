import NativeShell
import UIKit

@main
final class AppDelegate: UIResponder, UIApplicationDelegate {
  func application(_ application: UIApplication, didFinishLaunchingWithOptions options: [UIApplication.LaunchOptionsKey: Any]?) -> Bool {
    CrashLog.install()
    // Before launch ends: the tap that started the app reaches this delegate right after.
    PushCenter.shared.start()
    return true
  }

  func application(_ application: UIApplication, didRegisterForRemoteNotificationsWithDeviceToken deviceToken: Data) {
    PushCenter.shared.registered(deviceToken)
  }

  func application(_ application: UIApplication, didFailToRegisterForRemoteNotificationsWithError error: Error) {
    PushCenter.shared.failed(error)
  }

  /// A content-available push: a live_state one updates the Live Activity and widgets with the app closed, a
  /// withdraw one takes back a notification whose question was answered.
  func application(
    _ application: UIApplication,
    didReceiveRemoteNotification userInfo: [AnyHashable: Any],
    fetchCompletionHandler completionHandler: @escaping (UIBackgroundFetchResult) -> Void
  ) {
    let data = PushData.of(userInfo)
    if let tag = data["mewla_withdraw"] {
      Task { @MainActor in
        if let item = data["calendar_id"] {
          // Told in Chat, a calendar item does not ring too: the alert this phone armed goes as well.
          await CalendarAlerts.cancelItem(item)
        } else {
          await PushCenter.withdraw(tag: tag, workerId: data["worker_id"] ?? "")
        }
        completionHandler(.newData)
      }
      return
    }
    LivePush.receive(userInfo, state: application.applicationState, done: completionHandler)
  }
}

/// The whole app is client/ui on NSH; this host gives it what only the platform has:
/// the Keychain, the camera reader, the terminal view, the links the system opens, notifications,
/// the Live Activity and widgets, calendar alerts, zones and pickers and, in a debug build linked
/// with NativeShellDev, hot reload from `nsh dev`.
final class SceneDelegate: UIResponder, UIWindowSceneDelegate {
  var window: UIWindow?
  private let app = NshAppView()
  private let secure = SecureStore()
  private var launch: OtaLaunch?

  func scene(_ scene: UIScene, willConnectTo session: UISceneSession, options: UIScene.ConnectionOptions) {
    guard let scene = scene as? UIWindowScene else { return }
    app.onError = { [weak self] in NSLog("Mewla: %@", $0); CrashLog.js($0); self?.launch?.onAppError() }
    CrashLog.register(app)
    ScanHost.register(app)
    GoogleSignInHost.register(app)
    LinkTransportHost.register(app)
    app.register(component: "mewla.qrScanner") { QrScanner($0) }
    app.register(component: "mewla.terminal") { TerminalComponent($0) }
    app.register(component: "mewla.genuiCard") { GenuiCard($0) }
    app.handle("secure.get") { [secure] data in try secure.get(Self.field(data, "key")) }
    app.handle("secure.set") { [secure] data in try secure.set(Self.field(data, "key"), Self.field(data, "value")); return nil }
    app.handle("secure.remove") { [secure] data in try secure.remove(Self.field(data, "key")); return nil }
    PushHost.register(app)
    LiveHost.register(app)
    CalendarHost.register(app)
    // The in-app update (client/ui/update): this binary's identity and where it was distributed
    // (Info.plist MewlaDistribution from the MEWLA_IOS_DISTRIBUTION build setting). The version is the
    // release (MewlaVersion), not the marketing version: a TestFlight build's is its train, e.g. 0.4.
    app.handle("update.info") { _ -> Any? in
      let info = Bundle.main.infoDictionary ?? [:]
      return [
        "distribution": info["MewlaDistribution"] as? String ?? "none",
        "appId": Bundle.main.bundleIdentifier ?? "",
        "version": info["MewlaVersion"] as? String ?? "",
        "build": info["CFBundleVersion"] as? String ?? "",
      ] as [String: Any]
    }
    // The app's code again, as the package it downloaded (OtaLaunch.restart, client/ui/update/packageUpdate.ts). After
    // the answer: the code that asked ends with the restart.
    app.handle("update.restart") { [weak self] _ -> Any? in
      if let why = self?.launch == nil ? "this app takes no packages" : self?.launch?.cannotRestart {
        throw NSError(domain: "Mewla", code: 3, userInfo: [NSLocalizedDescriptionKey: why])
      }
      DispatchQueue.main.async { self?.launch?.restart() }
      return nil
    }
    _ = FilesHost(app)

    let window = UIWindow(windowScene: scene)
    window.rootViewController = HostController(app: app)
    window.makeKeyAndVisible()
    self.window = window
    load()
    PushCenter.shared.attach(app)
    options.urlContexts.forEach { open($0.url) }
  }

  func scene(_ scene: UIScene, openURLContexts contexts: Set<UIOpenURLContext>) {
    contexts.forEach { open($0.url) }
  }

  /// A `mewla://` link; the app holds the event until it listens.
  private func open(_ url: URL) {
    app.send("links.open", ["url": url.absoluteString])
  }

  /// The Dev app runs from its `nsh dev` server when it answers. Otherwise NSH's launcher runs a newer OTA package of the
  /// app's code when one verifies (release builds carry nsh/assets/nsh-updater.json, project.yml), else the bundled code
  /// (OtaLaunch).
  private func load() {
    let params: [String: Any] = ["deviceName": UIDevice.current.name, "googleLoopback": true]
    app.params = params
    #if DEBUG
    // client/scripts/dev-ios.sh passes the dev server; the release framework refuses it.
    if let dev = UserDefaults.standard.string(forKey: "devServer"), let url = URL(string: dev), (try? app.connectDevServer(url)) != nil { return }
    #endif
    do {
      guard let bundle = Bundle.main.url(forResource: "bundle", withExtension: "nshc", subdirectory: "nsh") else {
        throw NSError(domain: "Mewla", code: 1, userInfo: [NSLocalizedDescriptionKey: "the app bundle is missing"])
      }
      let launch = OtaLaunch(updates: OtaLaunch.updates(bundle: bundle.deletingLastPathComponent()), run: { [app] more in
        app.params = params.merging(more) { $1 }
        try app.loadBundle(at: bundle)
      })
      self.launch = launch
      try launch.load()
    } catch {
      NSLog("Mewla: cannot load: %@", String(describing: error))
    }
  }

  private static func field(_ data: Any?, _ name: String) throws -> String {
    guard let value = (data as? [String: Any])?[name] as? String else {
      throw NSError(domain: "Mewla", code: 2, userInfo: [NSLocalizedDescriptionKey: "\(name) is required"])
    }
    return value
  }
}

final class HostController: UIViewController {
  let app: NshAppView
  init(app: NshAppView) {
    self.app = app
    super.init(nibName: nil, bundle: nil)
  }

  @available(*, unavailable)
  required init?(coder: NSCoder) { fatalError("not from a storyboard") }

  override func viewDidLoad() {
    super.viewDidLoad()
    app.translatesAutoresizingMaskIntoConstraints = false
    view.addSubview(app)
    NSLayoutConstraint.activate([
      app.topAnchor.constraint(equalTo: view.topAnchor),
      app.bottomAnchor.constraint(equalTo: view.bottomAnchor),
      app.leadingAnchor.constraint(equalTo: view.leadingAnchor),
      app.trailingAnchor.constraint(equalTo: view.trailingAnchor),
    ])
  }

  override var preferredStatusBarStyle: UIStatusBarStyle { NshAppView.preferredStatusBarStyle }
  override var prefersStatusBarHidden: Bool { NshAppView.prefersStatusBarHidden }
  override var preferredStatusBarUpdateAnimation: UIStatusBarAnimation { NshAppView.preferredStatusBarUpdateAnimation }
}
