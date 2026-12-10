// Served at the top of every HTML page under /session-page/ (session_page.go). The page runs in an opaque
// sandbox, where the browser throws on localStorage, sessionStorage and document.cookie; a page that reads
// them as it starts (a Slidev deck, a Vite or Vue app) stopped there with nothing drawn. Where an access
// throws, it is given one kept in memory for this load instead. Nothing reaches the daemon's origin.
// ASCII only, no closing script tag.
(function () {
  function memoryStorage() {
    var items = new Map();
    var api = {
      getItem: function (key) { key = String(key); return items.has(key) ? items.get(key) : null; },
      setItem: function (key, value) { items.set(String(key), String(value)); },
      removeItem: function (key) { items.delete(String(key)); },
      clear: function () { items.clear(); },
      key: function (index) { var keys = Array.from(items.keys()); return index >= 0 && index < keys.length ? keys[index] : null; }
    };
    return new Proxy(api, {
      get: function (target, name) {
        if (name === "length") return items.size;
        if (typeof name === "symbol" || name in target) return target[name];
        return api.getItem(name);
      },
      set: function (target, name, value) {
        if (typeof name === "symbol" || name in target) return false;
        api.setItem(name, value);
        return true;
      },
      has: function (target, name) { return name in target || items.has(String(name)); },
      deleteProperty: function (target, name) { api.removeItem(name); return true; },
      ownKeys: function () { return Array.from(items.keys()); },
      getOwnPropertyDescriptor: function (target, name) {
        return items.has(String(name)) ? { value: items.get(String(name)), writable: true, enumerable: true, configurable: true } : undefined;
      }
    });
  }
  ["localStorage", "sessionStorage"].forEach(function (name) {
    try { window[name]; } catch (refused) {
      try { Object.defineProperty(window, name, { value: memoryStorage(), configurable: true, enumerable: true }); } catch (e) {}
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
})();
