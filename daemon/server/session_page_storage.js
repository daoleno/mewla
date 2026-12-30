// Served at the top of every HTML page under /session-page/ (session_page.go), and called with what the page's
// localStorage holds. The page runs in an opaque sandbox, where the browser throws on localStorage,
// sessionStorage and document.cookie; a page that reads them as it starts (a Slidev deck, a Vite or Vue app)
// stopped there with nothing drawn. Where an access throws, it is given one of its own instead. localStorage
// starts as the computer kept it for this file and its changes are posted back below the page's grant
// (session_page_store.go); sessionStorage and cookies last for this load. Nothing reaches the daemon's origin.
// ASCII only, no closing script tag.
(function (kept) {
  // As a browser bounds one origin's storage: keys and values, in UTF-16 units.
  var limit = 5 * 1024 * 1024;

  function storage(entries, keep) {
    var items = new Map(entries);
    var used = 0;
    items.forEach(function (value, key) { used += key.length + value.length; });
    var own = {
      getItem: function (key) { key = String(key); return items.has(key) ? items.get(key) : null; },
      setItem: function (key, value) {
        key = String(key); value = String(value);
        var had = items.get(key);
        if (had === value) return;
        var next = used + value.length - (had === undefined ? -key.length : had.length);
        if (keep && next > limit && next > used) throw new DOMException("The page's storage is full.", "QuotaExceededError");
        used = next;
        items.set(key, value);
        if (keep) keep.changed(key, value);
      },
      removeItem: function (key) {
        key = String(key);
        if (!items.has(key)) return;
        used -= key.length + items.get(key).length;
        items.delete(key);
        if (keep) keep.changed(key, null);
      },
      clear: function () {
        items.clear();
        used = 0;
        if (keep) keep.cleared();
      },
      key: function (index) { var keys = Array.from(items.keys()); return index >= 0 && index < keys.length ? keys[index] : null; }
    };
    // A page may ask whether it is a Storage before it trusts it to keep anything.
    var api = Object.create(window.Storage ? window.Storage.prototype : Object.prototype);
    Object.keys(own).forEach(function (name) { Object.defineProperty(api, name, { value: own[name], configurable: true }); });
    return new Proxy(api, {
      get: function (target, name) {
        if (name === "length") return items.size;
        if (typeof name === "symbol" || name in target) return target[name];
        return items.get(name);
      },
      set: function (target, name, value) {
        if (typeof name === "symbol" || name in target) return false;
        own.setItem(name, value);
        return true;
      },
      has: function (target, name) { return name in target || items.has(String(name)); },
      deleteProperty: function (target, name) { own.removeItem(name); return true; },
      ownKeys: function () { return Array.from(items.keys()); },
      getOwnPropertyDescriptor: function (target, name) {
        return items.has(String(name)) ? { value: items.get(String(name)), writable: true, enumerable: true, configurable: true } : undefined;
      }
    });
  }

  // Sends localStorage's changes: at once after a quiet moment (a tap, then the page closed), then at most one
  // send in 150 ms. Every send carries all that is not yet acknowledged, so sends may overtake each other.
  function keeper(url) {
    var writer = Math.random().toString(36).slice(2) + Date.now().toString(36);
    var changes = new Map();
    var count = 0, sent = 0, clearedAt = 0, last = 0, failures = 0, held = 0, due = false, timer = 0;

    function send() {
      due = false;
      clearTimeout(timer);
      timer = 0;
      if (count === sent && !failures) return;
      if (!changes.size && !clearedAt) return;
      var upto = count;
      var body = JSON.stringify({ writer: writer, n: upto, clear: clearedAt > 0, changes: Array.from(changes, function (c) { return [c[0], c[1].value]; }) });
      // A request that outlives its page carries 64 KB at most, all of them together.
      var size = new Blob([body]).size;
      var outlives = held + size < 60000;
      if (outlives) held += size;
      sent = upto;
      last = Date.now();
      function done(status) {
        if (outlives) held -= size;
        // Refused for what it is (the link too old, the store full): sending it again changes nothing.
        if (status >= 200 && status < 500 && status !== 408 && status !== 429) {
          failures = 0;
          changes.forEach(function (change, key) { if (change.at <= upto) changes.delete(key); });
          if (clearedAt <= upto) clearedAt = 0;
          return;
        }
        failures += 1;
        if (!timer) timer = setTimeout(send, Math.min(30000, 1000 * Math.pow(2, failures)));
      }
      try {
        window.fetch(url, { method: "POST", body: body, keepalive: outlives }).then(function (r) { done(r.status); }, function () { done(0); });
      } catch (e) { done(0); }
    }
    function plan() {
      var wait = last + 150 - Date.now();
      if (wait <= 0) {
        if (!due) { due = true; Promise.resolve().then(send); }
      } else if (!timer) {
        timer = setTimeout(send, wait);
      }
    }
    // Leaving or loading again: what waits goes now, ahead of the next document's request.
    window.addEventListener("beforeunload", send);
    window.addEventListener("pagehide", send);
    document.addEventListener("visibilitychange", send);
    return {
      changed: function (key, value) { changes.set(key, { value: value, at: ++count }); plan(); },
      cleared: function () { changes.clear(); clearedAt = ++count; plan(); }
    };
  }

  ["localStorage", "sessionStorage"].forEach(function (name) {
    try { window[name]; } catch (refused) {
      var grant = location.pathname.match(/^\/session-page\/[^/]+\//);
      var keeps = name === "localStorage" && kept && grant;
      var given = storage(keeps ? kept.items : [], keeps ? keeper(location.origin + grant[0] + ".mewla-store") : null);
      try { Object.defineProperty(window, name, { value: given, configurable: true, enumerable: true }); } catch (e) {}
    }
  });
  try { document.cookie; } catch (refused) {
    var jar = new Map();
    try {
      Object.defineProperty(document, "cookie", {
        configurable: true,
        get: function () { return Array.from(jar, function (c) { return c[0] + "=" + c[1]; }).join("; "); },
        set: function (value) {
          value = String(value);
          var pair = value.split(";")[0], at = pair.indexOf("=");
          var key = (at < 0 ? "" : pair.slice(0, at)).trim(), kept = (at < 0 ? pair : pair.slice(at + 1)).trim();
          if (/;\s*(max-age\s*=\s*(0|-)|expires\s*=\s*thu,\s*01\s*jan\s*1970)/i.test(value)) jar.delete(key); else jar.set(key, kept);
        }
      });
    } catch (e) {}
  }
})
