// Served with the storage script at the top of every HTML page under /session-page/ (session_page.go): the page's
// download links save. The page runs in an opaque sandbox, so no file is its own origin's and a browser ignores
// `download` there (a film's Download link played it instead); a web view in the app saves nothing by itself. A
// click on such a link, or on a file that cannot be shown, asks the computer for an attachment (a browser) or the
// app to save it (client/ui/more/files/FilePreview.tsx, which sets __mewlaAppSaves). ASCII only, no closing
// script tag.
(function () {
  var grant = location.pathname.match(/^\/session-page\/[^/]+\//);
  if (!grant || window.__mewlaPageSaves) return;
  window.__mewlaPageSaves = true;
  var unshown = /\.(7z|aab|apk|appimage|bin|bz2|deb|dmg|docx?|epub|exe|gz|ipa|iso|mkv|msi|pkg|pptx?|rar|rpm|tar|tgz|xlsx?|xz|zip)$/i;
  window.addEventListener("click", function (event) {
    if (event.defaultPrevented || event.button !== 0) return;
    var link = event.target && event.target.closest ? event.target.closest("a[href]") : null;
    if (!link) return;
    var url;
    try { url = new URL(link.href, location.href); } catch (e) { return; }
    if (url.href.indexOf(location.origin + grant[0]) !== 0) return;
    // Android's web view shows no PDF.
    var unviewable = unshown.test(url.pathname) || (window.nsh && /Android/.test(navigator.userAgent) && /\.pdf$/i.test(url.pathname));
    if (!link.hasAttribute("download") && !unviewable) return;
    var name = link.getAttribute("download");
    if (!name) {
      name = url.pathname.slice(url.pathname.lastIndexOf("/") + 1);
      try { name = decodeURIComponent(name); } catch (e) {}
    }
    url.hash = "";
    if (window.nsh) {
      // An app from before it saved these: the link does what it did.
      if (!window.__mewlaAppSaves || !window.nsh.postMessage) return;
      event.preventDefault();
      window.nsh.postMessage(JSON.stringify({ download: url.href, name: name }));
      return;
    }
    event.preventDefault();
    url.searchParams.set("disposition", "attachment");
    url.searchParams.set("filename", name);
    location.assign(url.href);
  });
})();
