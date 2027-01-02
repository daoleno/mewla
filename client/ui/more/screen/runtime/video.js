// The picture as pushed video: the computer offers one H.264 track and two
// data channels over WebRTC, and this page answers. The signalling (offer,
// answer, candidates) goes through the host, on the authenticated Mewla link;
// the media and input go peer to peer (DTLS-SRTP). The <video> element plays
// with the platform's decoder: no per-frame bridge, no JavaScript decode.
//
// Input goes back as RFB client messages, each led by a sequence number:
// "input" (reliable, ordered) carries keys, button changes, the wheel, pixel
// scrolls (Mewla's message 250, where the offer says fine_scroll), each
// press's time on this device (Mewla's message 249, where the offer says
// stamps) and the clipboard (core/screen/clipboardWire, where the offer says clipboard), which comes back on it too
// when the person copied something there; "pointer" (unordered, never resent) carries moves only, which
// the computer drops when they arrive after a later reliable message.

import { clipboardHello, clipboardPieces, ClipboardReader } from "../../../../core/screen/clipboardWire";

export function createVideoPicture(doc, handlers) {
  const video = doc.createElement("video");
  video.muted = true;
  video.autoplay = true;
  video.playsInline = true;
  video.setAttribute("playsinline", "");
  video.setAttribute("muted", "");
  video.disablePictureInPicture = true;
  video.tabIndex = 0;
  video.className = "picture";
  // No picture until the first frame: Android's WebView otherwise paints its own default poster (a grey
  // play button) in the element's default box. The viewer covers the element until a frame is shown.
  video.poster = "data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7";

  const pc = new RTCPeerConnection({ bundlePolicy: "max-bundle" });
  let input = null;
  let pointer = null;
  let seq = 0;
  let lastMask = 0;
  // The computer takes each press's time on this device (its offer's stamps).
  let stamps = false;
  // The computer takes and gives clipboards (its offer's clipboard).
  let clipboards = false;
  const copied = new ClipboardReader();
  let width = 0;
  let height = 0;
  let closed = false;
  let idle = !!handlers.standby;
  const pendingIce = [];
  // Keys, clicks and paste from before the input channel opened, sent in order once it does.
  const pendingInput = [];
  let pressedAt;
  let sentTap = false;
  let checkChange;
  let expireChange;

  pc.ondatachannel = (event) => {
    const channel = event.channel;
    channel.binaryType = "arraybuffer";
    if (channel.label === "input") {
      input = channel;
      channel.onmessage = (message) => {
        const bytes = new Uint8Array(message.data);
        // A Mac's front app became a terminal, or is one no longer (daemon/screencast/front.go).
        if (bytes[0] === 247 && bytes.length === 2) return handlers.terminal?.(bytes[1] === 1);
        const content = copied.take(bytes);
        if (content) handlers.copied?.(content);
      };
      channel.onopen = () => {
        if (clipboards) sendReliable(clipboardHello());
        for (const bytes of pendingInput.splice(0)) sendReliable(bytes);
      };
    }
    else if (channel.label === "pointer") pointer = channel;
  };
  pc.ontrack = (event) => {
    const receiver = event.receiver;
    // Show each picture as soon as it is decoded: a screen has no audio to keep in step with.
    try { receiver.jitterBufferTarget = 0; } catch {}
    try { receiver.playoutDelayHint = 0; } catch {}
    video.srcObject = event.streams[0] || new MediaStream([event.track]);
    play();
  };
  pc.onicecandidate = (event) => {
    handlers.signal({ type: "ice", candidate: event.candidate ? event.candidate.toJSON() : null });
  };
  pc.onconnectionstatechange = () => {
    if (!closed && pc.connectionState === "failed") handlers.failed();
  };

  function play() {
    const p = video.play();
    if (p && p.catch) p.catch(() => {});
  }

  function sized() {
    if (!video.videoWidth || !video.videoHeight) return;
    if (video.videoWidth === width && video.videoHeight === height) return;
    width = video.videoWidth;
    height = video.videoHeight;
    video.style.width = `${width}px`;
    video.style.height = `${height}px`;
    handlers.resized(width, height);
  }
  video.addEventListener("loadeddata", () => {
    if (!closed) handlers.timing?.("ready", 0);
  }, { once: true });
  video.addEventListener("loadedmetadata", sized);
  video.addEventListener("resize", sized);

  // Every picture shown, for the frame rate and the input-to-picture timing.
  const onFrame = (now, metadata) => {
    if (closed) return;
    sized();
    handlers.frame(metadata);
    if (checkChange?.(now, metadata)) checkChange = null;
    video.requestVideoFrameCallback?.(onFrame);
  };
  if (video.requestVideoFrameCallback) video.requestVideoFrameCallback(onFrame);
  else video.addEventListener("timeupdate", () => onFrame(performance.now()));

  async function signal(message) {
    if (closed || !message) return;
    try {
      if (message.type === "rtc" && message.sdp_type === "offer") {
        stamps = message.stamps === true;
        clipboards = message.clipboard === true;
        // An older computer's offer does not say whether its video carries the cursor (undefined): the viewer decides.
        handlers.offered?.({ fineScroll: message.fine_scroll === true, cursor: typeof message.cursor === "boolean" ? message.cursor : undefined });
        // The relay's TURN (and STUN), for when there is no direct path.
        if (Array.isArray(message.ice_servers) && message.ice_servers.length) {
          try { pc.setConfiguration({ ...pc.getConfiguration(), iceServers: message.ice_servers.map((server) => ({ urls: server.urls, username: server.username, credential: server.credential })) }); } catch {}
        }
        await pc.setRemoteDescription({ type: "offer", sdp: message.sdp });
        for (const candidate of pendingIce.splice(0)) await pc.addIceCandidate(candidate).catch(() => {});
        const answer = await pc.createAnswer();
        await pc.setLocalDescription(answer);
        handlers.signal({ type: "rtc", sdp_type: "answer", sdp: pc.localDescription.sdp });
      } else if (message.type === "ice" && message.candidate) {
        if (!pc.remoteDescription) pendingIce.push(message.candidate);
        else await pc.addIceCandidate(message.candidate).catch(() => {});
      }
    } catch {
      handlers.failed();
    }
  }

  function sendReliable(bytes) {
    if (idle) return;
    if (!input || input.readyState !== "open") {
      if (!closed && pendingInput.length < 512) pendingInput.push(bytes);
      return;
    }
    const out = new Uint8Array(4 + bytes.length);
    new DataView(out.buffer).setUint32(0, ++seq >>> 0);
    out.set(bytes, 4);
    input.send(out);
    if (bytes[0] === 5 && (bytes[1] & 1) && !sentTap) {
      sentTap = true;
      const sent = performance.now();
      // Finish sending the release (including queued presses) before sampling.
      queueMicrotask(() => {
        if (closed || !handlers.timing) return;
        handlers.timing("tap", sent - pressedAt);
        if (video.readyState < 2) return;
        checkChange = watchChange(doc, video, sent, handlers.timing);
        expireChange = setTimeout(() => { checkChange = null; }, 3000);
      });
    }
  }

  function sendPointer(x, y, mask) {
    if (idle) return;
    if (mask === lastMask && pointer && pointer.readyState === "open") {
      const out = new Uint8Array(8);
      const view = new DataView(out.buffer);
      view.setUint32(0, ++seq >>> 0);
      view.setUint16(4, x);
      view.setUint16(6, y);
      pointer.send(out);
      return;
    }
    if (mask & ~lastMask & 1) {
      pressedAt ??= performance.now();
      checkChange = null; // do not credit a later tap to the first
    }
    // A press carries this device's time: taps that a stalled link lets through at once still reach the computer as far
    // apart as the person made them, never as one double or triple click (12-01, the owner's phone on a Mac).
    if (stamps && mask & ~lastMask & 7) {
      const stamp = new Uint8Array(8);
      stamp[0] = 249;
      new DataView(stamp.buffer).setUint32(4, Math.round(performance.now()) >>> 0);
      sendReliable(stamp);
    }
    lastMask = mask;
    sendReliable(new Uint8Array([5, mask, x >> 8, x & 255, y >> 8, y & 255]));
  }

  function key(keysym, down) {
    const out = new Uint8Array(8);
    out[0] = 4;
    out[1] = down ? 1 : 0;
    new DataView(out.buffer).setUint32(4, keysym >>> 0);
    sendReliable(out);
  }

  // A scroll by picture pixels at (x, y), where the computer said it takes them (its offer's fine_scroll):
  // Mewla's own client message 250, never sent to a computer that did not offer it.
  function scroll(x, y, dx, dy) {
    const out = new Uint8Array(10);
    const view = new DataView(out.buffer);
    out[0] = 250;
    view.setUint16(2, x);
    view.setUint16(4, y);
    view.setInt16(6, Math.max(-32768, Math.min(32767, dx)));
    view.setInt16(8, Math.max(-32768, Math.min(32767, dy)));
    sendReliable(out);
  }

  // The person's clipboard becomes the computer's: { text } or { png }. False when the computer takes none (an older
  // one, a Windows PC) or it holds too much: nothing was sent.
  function clipboard(content) {
    const pieces = clipboards ? clipboardPieces(content) : [];
    for (const bytes of pieces) sendReliable(bytes);
    return pieces.length > 0;
  }

  // What arrived in the last call, for the bandwidth line, the decoder's own count of the picture's freezes and
  // dropped frames since the view opened, and the pair this end sends over by its candidates' kinds (never an
  // address): for the computer's one log line per view.
  let lastBytes = 0;
  const quality = { freezes: 0, freezeMs: 0, dropped: 0, pair: "" };
  async function received() {
    let bytes = 0;
    try {
      const report = await pc.getStats();
      let selected = "";
      report.forEach((s) => {
        if (s.type === "transport" && s.selectedCandidatePairId) selected = s.selectedCandidatePairId;
        if (s.type !== "inbound-rtp" || s.kind !== "video") return;
        bytes = s.bytesReceived || 0;
        quality.freezes = s.freezeCount || 0;
        quality.freezeMs = Math.round((s.totalFreezesDuration || 0) * 1000);
        quality.dropped = s.framesDropped || 0;
      });
      const pair = selected && report.get(selected);
      if (pair) quality.pair = `${candidateKind(report.get(pair.localCandidateId))}>${candidateKind(report.get(pair.remoteCandidateId))}`;
    } catch {}
    const delta = Math.max(0, bytes - lastBytes);
    lastBytes = bytes;
    return delta;
  }

  return {
    element: video,
    enableClipboard() {
      if (idle || clipboards) return;
      clipboards = true;
      if (input?.readyState === "open") sendReliable(clipboardHello());
    },
    reveal() { idle = false; },
    park() {
      idle = true;
      lastMask = 0;
      clipboards = false;
      pressedAt = undefined;
      sentTap = false;
      checkChange = null;
      clearTimeout(expireChange);
      pendingInput.length = 0;
      return seq >>> 0;
    },
    signal,
    sendPointer,
    key,
    clipboard,
    get clipboards() { return clipboards; },
    scroll,
    received,
    quality,
    play,
    get width() { return width; },
    get height() { return height; },
    close() {
      closed = true;
      clearTimeout(expireChange);
      checkChange = null;
      try { pc.close(); } catch {}
      video.srcObject = null;
      video.remove();
    },
  };
}

// Only for the first primary press. A frame callback alone counts repeats of
// the old page. Compare the video (no local tap ring) to a tiny local sample.
// Only elapsed times leave this closure. Never retain a sample across views.
function watchChange(doc, video, sent, timing) {
  const width = 48, height = 32;
  let context;
  function sample() {
    try {
      context.drawImage(video, 0, 0, width, height);
      return context.getImageData(0, 0, width, height).data;
    } catch { return null; }
  }
  try {
    const canvas = doc.createElement("canvas");
    canvas.width = width;
    canvas.height = height;
    context = canvas.getContext("2d", { willReadFrequently: true });
  } catch { return null; }
  const before = sample();
  if (!before) return null;
  let changed = false;
  return (now, metadata) => {
    // Ignore frames already in the receiver when the press went out.
    if (now < sent || now - sent > 3000 || metadata?.receiveTime < sent || metadata?.presentationTime < sent) return;
    const after = sample();
    if (!after) return;
    let count = 0;
    for (let i = 0; i < before.length; i += 4) {
      if (Math.abs(after[i] - before[i]) + Math.abs(after[i + 1] - before[i + 1]) + Math.abs(after[i + 2] - before[i + 2]) >= 72) count++;
    }
    // Ignore codec noise. Distinguish feedback on a button from a larger redraw.
    if (!changed && count >= 4) {
      changed = true;
      timing("change", now - sent);
    }
    if (count >= width * height / 8) {
      timing("redraw", now - sent);
      return true;
    }
  };
}

// A candidate's kind as the computer's log names it: its type and where its address is ("host/near", "srflx/public",
// "relay"; "/unknown" when the browser hides the address), and "/tcp" for ICE over TCP.
export function candidateKind(candidate) {
  if (!candidate) return "unknown";
  const type = candidate.candidateType || "unknown";
  if (type === "relay") return "relay";
  const kind = `${type}/${addressClass(candidate.address || candidate.ip || "")}`;
  return candidate.protocol === "tcp" ? `${kind}/tcp` : kind;
}

function addressClass(address) {
  const a = String(address).toLowerCase();
  if (!a) return "unknown";
  if (a.endsWith(".local")) return "near";
  const v4 = a.match(/^(\d+)\.(\d+)\.\d+\.\d+$/);
  if (v4) {
    const [x, y] = [Number(v4[1]), Number(v4[2])];
    if (x === 10 || x === 127 || (x === 172 && y >= 16 && y < 32) || (x === 192 && y === 168) || (x === 169 && y === 254) || (x === 100 && y >= 64 && y < 128)) return "near";
    return "public";
  }
  if (a === "::1" || a.startsWith("fe80:") || a.startsWith("fc") || a.startsWith("fd")) return "near";
  return "public";
}
