// The Mac and Android downloads for a visitor in mainland China, where GitHub's release files crawl or reset: the first mirror in
// /get/mirrors.txt, when there is one (install.sh reads the same list). The file is the same, and the Mac or phone
// checks its signature when it installs. No mirror, or anyone else: GitHub.
// The App Store has no Mewla in mainland China (every link to it opens the store's front page there), so there the iPhone
// button goes to TestFlight, and the line under it offers the App Store to an Apple Account from another region
// (.mainland in the page, in place of .elsewhere).
(() => {
  const GITHUB = "https://github.com/daoleno/mewla/releases/latest/download/";
  const MAINLAND = ["Asia/Shanghai", "Asia/Chongqing", "Asia/Chungking", "Asia/Harbin", "Asia/Urumqi", "Asia/Kashgar", "PRC"];

  let zone = "";
  try {
    zone = Intl.DateTimeFormat().resolvedOptions().timeZone || "";
  } catch {
    return;
  }
  if (!MAINLAND.includes(zone)) return;

  for (const link of document.querySelectorAll('a.download[href^="https://apps.apple.com/"]')) {
    link.href = "https://testflight.apple.com/join/mG4MkEp3";
    link.lastChild.textContent = link.lastChild.textContent.replace("App Store", "TestFlight");
  }
  for (const line of document.querySelectorAll(".elsewhere")) line.hidden = true;
  for (const line of document.querySelectorAll(".mainland")) line.hidden = false;

  const firstMirror = (text) => {
    for (const raw of text.split("\n")) {
      const line = raw.replace(/#.*/, "").trim().replace(/\/+$/, "");
      if (/^https:\/\/[A-Za-z0-9.-]+(\/[A-Za-z0-9._~/-]*)?$/.test(line)) return line;
    }
    return "";
  };

  fetch(new URL("/get/mirrors.txt", document.baseURI), { cache: "no-cache" })
    .then((response) => (response.ok ? response.text() : ""))
    .then((text) => {
      const mirror = firstMirror(text);
      if (!mirror) return;
      for (const link of document.querySelectorAll(`a[href^="${GITHUB}"]`)) {
        link.href = `${mirror}/releases/latest/download/${link.getAttribute("href").slice(GITHUB.length)}`;
      }
    })
    .catch(() => {
      // GitHub stays the download.
    });
})();
