// What the band app does with a message from the phone. No band calls in here, so it runs under node in the tests.
//
// Phone -> band : {"t":"num","n":2,"r":3,"id":1766612345678}   n = things that wait for him, r = running, id = the phone's clock in ms, new for every send
// Band  -> phone: {"t":"ready"}                            the app is open and listening
//                 {"t":"ack","id":1766612345678,"ok":1}     written to the file (ok 0: not written, err says why)
// File for the face, one key=value per line: v, n and r (empty until numbers came), id, at (the band's clock, seconds)
export const FILE = "internal://files/link.txt";

export function parse(event) {
  const raw = event && event.data !== undefined ? event.data : event;
  let msg = raw;
  if (typeof raw === "string") {
    try { msg = JSON.parse(raw); } catch (e) { return null; }
  }
  if (!msg || typeof msg !== "object" || msg.t !== "num") return null;
  const n = msg.n, r = msg.r, id = msg.id;
  if (typeof n !== "number" || n % 1 !== 0 || n < 0 || n > 9999) return null;
  if (typeof r !== "number" || r % 1 !== 0 || r < 0 || r > 9999) return null;
  if (typeof id !== "number" || id % 1 !== 0 || id <= 0) return null;
  return { n: n, r: r, id: id };
}

export function text(num, nowMs) {
  return "v=1\nn=" + (num ? num.n : "") + "\nr=" + (num ? num.r : "") + "\nid=" + (num ? num.id : "") + "\nat=" + Math.floor(nowMs / 1000) + "\n";
}

export function readNumbers(content) {
  const m = /^v=1\nn=(\d+)\nr=(\d+)\n/.exec(String(content || ""));
  return m ? { n: Number(m[1]), r: Number(m[2]) } : null;
}

// deps: file (@system.file), send(object), now() in ms, show(state, { n, r } or null)
export function createLink(deps) {
  let got = false;   // a number that came during start() is never overwritten by the empty first file
  function start() {
    // The first opening leaves a file without a number: the face can prove "band app -> file -> face" before the phone is there.
    deps.file.readText({
      uri: FILE,
      success: (r) => {
        const n = readNumbers(r && r.text);
        if (got) return;
        if (n === null) first(); else deps.show("have", n);
      },
      fail: first
    });
  }
  function first() {
    if (got) return;
    deps.file.writeText({
      uri: FILE,
      text: text(null, deps.now()),
      success: () => { if (!got) deps.show("wait", null); },
      fail: () => { if (!got) deps.show("nofile", null); }
    });
  }
  function message(event) {
    const num = parse(event);
    if (!num) return false;
    got = true;
    deps.file.writeText({
      uri: FILE,
      text: text(num, deps.now()),
      success: () => { deps.show("saved", num); deps.send({ t: "ack", id: num.id, ok: 1 }); },
      fail: (data, code) => { deps.show("nofile", num); deps.send({ t: "ack", id: num.id, ok: 0, err: String(code) }); }
    });
    return true;
  }
  return { start: start, message: message, ready: () => deps.send({ t: "ready" }) };
}
