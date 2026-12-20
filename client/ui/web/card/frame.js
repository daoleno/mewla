// An agent's UI card in the browser (client/ui/web/host.js, `mewla.genuiCard`): the frame's script.
//
// The page makes the frame `sandbox="allow-scripts"` (an opaque origin: no storage, cookies or
// access to the page) with a policy of its own beside the page's: `connect-src 'none'` (no fetch,
// XHR, WebSocket or beacon; WebRTC, which the policy does not cover, is removed below), images only
// from data: and blob:, no frames, forms or workers. So this
// script never fetches anything: the page posts it NSH's card runtime (WebAssembly bytes) and the
// card's bundle, and it imports NSH's web runtime from the page's origin, which serves those files
// to any origin (daemon/server/web_ui.go). The card runs in this frame's realm (NSH runs an app in
// the page's realm where its own frame is unreachable), so the card can post anything this script
// can: the page trusts no message from the frame beyond `genui.*` of the shapes it checks.
//
// The bridge, as the native hosts have it (GenuiCard.kt, GenuiCard.swift, genui.rs):
//   page → frame  {type: "start", runtime, wasm, code, params}  once, after the frame says "loaded"
//                 {type: "event", name: "genui.scheme" | "genui.answered", payload}
//   frame → page  {type: "loaded"}, {type: "host", name, args} (the card's genui.* calls and posts),
//                 {type: "failed", message} (the card threw or would not load), {type: "failed", message, host: true}
//                 (NSH's runtime would not start here: not the card's fault), {type: "started"} once the engine is
//                 up (the card's own time starts then), {type: "beat"} each second after it (a card that keeps this
//                 frame's thread stops them, and the page removes the frame)

(function () {
  "use strict";

  // WebRTC reaches the network past connect-src (a STUN request leaves for any host; Chrome ignores
  // CSP `webrtc 'block'`): its constructors go before the card runs. A child frame the card makes is
  // another opaque origin (SecurityError), and it has no popups or workers, so no realm brings them back.
  ["RTCPeerConnection", "webkitRTCPeerConnection", "mozRTCPeerConnection", "RTCIceTransport", "RTCSctpTransport"].forEach(function (name) {
    try { delete window[name]; } catch (error) { /* not there */ }
  });

  var player = null;

  function tell(message) {
    parent.postMessage(message, "*");
  }

  function fail(error, host) {
    var message = { type: "failed", message: String((error && (error.message || error)) || "the card failed").slice(0, 2000) };
    if (host) message.host = true;
    tell(message);
  }

  function hostCall(name, args) {
    tell({ type: "host", name: String(name), args: args === undefined ? null : args });
    return null;
  }

  async function start(message) {
    try {
      var module = await import(message.runtime);
      player = await module.createPlayer(document.getElementById("card"), {
        wasm: new Response(message.wasm, { headers: { "Content-Type": "application/wasm" } }),
        host: { call: hostCall, post: hostCall },
        history: false,
        embedded: true,
        dark: message.params && message.params.scheme === "dark",
        onError: fail,
      });
    } catch (error) {
      fail(error, true);
      return;
    }
    tell({ type: "started" });
    setInterval(function () { tell({ type: "beat" }); }, 1000);
    var url = URL.createObjectURL(new Blob([message.code], { type: "text/javascript" }));
    try {
      await player.runModule(url, { appId: "ai.mewla.card", capabilities: JSON.stringify({ host: ["genui.*"] }), params: message.params });
    } finally {
      URL.revokeObjectURL(url);
    }
  }

  window.addEventListener("message", function (event) {
    if (event.source !== parent) return;
    var message = event.data || {};
    if (message.type === "event" && player) {
      try { player.hostEvent(String(message.name), message.payload === undefined ? null : message.payload); } catch (error) { fail(error); }
      return;
    }
    if (message.type === "start" && !player) start(message).catch(fail);
  });
  window.addEventListener("error", function (event) { fail(event.error || event.message); });
  window.addEventListener("unhandledrejection", function (event) { fail(event.reason); });
  tell({ type: "loaded" });
})();
