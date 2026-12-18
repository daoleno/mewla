import AuthenticationServices
import NativeShell
import Network
import UIKit

/// The Google client is gws's Desktop client. Its http redirect belongs to a loopback
/// listener, not an app scheme. Keep the phone in the foreground with the system auth sheet.
@MainActor
final class GoogleSignInHost: NSObject, ASWebAuthenticationPresentationContextProviding {
  private weak var window: UIWindow?
  private var session: ASWebAuthenticationSession?
  private var listeners: [NWListener] = []
  private var reply: CheckedContinuation<String?, Never>?
  private var id = ""
  private var state = ""
  private var ready = 0

  static func register(_ app: NshAppView) {
    let host = GoogleSignInHost()
    app.handle("app.googleSignIn") { [weak app] data -> Any? in
      guard let window = app?.window, let args = data as? [String: Any],
        let id = args["id"] as? String, let url = args["url"] as? String,
        let port = (args["port"] as? NSNumber)?.intValue, (1024...65535).contains(port)
      else { return nil }
      host.finish("")
      host.window = window
      return await host.open(id: id, url: url, port: UInt16(port), localhost: args["localhost"] as? Bool == true)
    }
    app.handle("app.googleStop") { data -> Any? in
      if (data as? [String: Any])?["id"] as? String == host.id { host.finish("") }
      return nil
    }
  }

  func presentationAnchor(for session: ASWebAuthenticationSession) -> ASPresentationAnchor {
    window ?? ASPresentationAnchor()
  }

  private func open(id: String, url: String, port: UInt16, localhost: Bool) async -> String? {
    self.id = id
    let nonce = UUID().uuidString
    state = nonce
    guard let google = URL(string: url + "&state=" + nonce), let localPort = NWEndpoint.Port(rawValue: port) else { return nil }
    return await withCheckedContinuation { continuation in
      reply = continuation
      DispatchQueue.main.asyncAfter(deadline: .now() + 600) { [weak self] in
        if self?.state == nonce { self?.finish("") }
      }
      let hosts = localhost ? ["127.0.0.1", "::1"] : ["127.0.0.1"]
      ready = 0
      do {
        for host in hosts {
          let parameters = NWParameters.tcp
          parameters.requiredLocalEndpoint = .hostPort(host: NWEndpoint.Host(host), port: localPort)
          let listener = try NWListener(using: parameters)
          listeners.append(listener)
          // NWListener's handlers are @Sendable, so they hop onto the main actor (the queue is .main already).
          listener.newConnectionHandler = { [weak self] connection in
            Task { @MainActor in
              guard let self, self.state == nonce else { connection.cancel(); return }
              connection.start(queue: .main)
              DispatchQueue.main.asyncAfter(deadline: .now() + 3) { connection.cancel() }
              self.read(connection, data: Data(), authority: "\(localhost ? "localhost" : "127.0.0.1"):\(port)", nonce: nonce)
            }
          }
          listener.stateUpdateHandler = { [weak self] status in
            Task { @MainActor in
              guard let self, self.state == nonce else { return }
              switch status {
              case .ready:
                self.ready += 1
                if self.ready == hosts.count { self.present(google, nonce: nonce) }
              case .failed, .waiting: self.finish(nil)
              default: break
              }
            }
          }
          listener.start(queue: .main)
        }
      } catch { finish(nil) }
    }
  }

  private func present(_ url: URL, nonce: String) {
    let sheet = ASWebAuthenticationSession(url: url, callbackURLScheme: nil) { [weak self] _, _ in
      Task { @MainActor in
        if self?.state == nonce { self?.finish("") }
      }
    }
    session = sheet
    sheet.presentationContextProvider = self
    if !sheet.start() { finish(nil) }
  }

  private func read(_ connection: NWConnection, data: Data, authority: String, nonce: String) {
    connection.receive(minimumIncompleteLength: 1, maximumLength: 16384 - data.count) { [weak self] bytes, _, _, _ in
      guard let self, self.state == nonce, let bytes, !bytes.isEmpty else { connection.cancel(); return }
      let header = data + bytes
      guard let text = String(data: header, encoding: .utf8) else { connection.cancel(); return }
      if !text.contains("\r\n\r\n") && header.count < 16384 {
        self.read(connection, data: header, authority: authority, nonce: nonce)
        return
      }
      let lines = text.components(separatedBy: "\r\n")
      let request = lines[0].components(separatedBy: " ")
      guard request.count == 3, request[0] == "GET", request[1].hasPrefix("/?"), request[1].count < 4002,
        lines.contains(where: { $0.lowercased() == "host: " + authority }),
        let query = URLComponents(string: request[1])?.queryItems,
        query.filter({ $0.name == "state" }).map({ $0.value }) == [nonce],
        query.contains(where: { $0.name == "error" || $0.name == "code" })
      else { connection.cancel(); return }
      let denied = query.contains(where: { $0.name == "error" })
      let response = "HTTP/1.1 200 OK\r\nCache-Control: no-store\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"
      connection.send(content: Data(response.utf8), completion: .contentProcessed { _ in connection.cancel() })
      self.finish(denied ? "" : "http://" + authority + request[1])
    }
  }

  private func finish(_ callback: String?) {
    state = ""
    listeners.forEach { $0.cancel() }
    listeners.removeAll()
    session?.cancel()
    session = nil
    reply?.resume(returning: callback)
    reply = nil
  }
}
