// The test page's script: an answer's <Html> part made exactly as the web host makes it (client/ui/web/host.js
// makeCardHtml) in the app's page for HTML (client/core/genui/htmlPage.ts), and beside it, a control: the same HTML in a
// frame with no sandbox and no policy, which must reach the honeypot (the attacks work; the walls stop them).
import { cardHtmlPage } from "../../../client/core/genui/htmlPage.ts";
import { makeCardHtml } from "../../../client/ui/web/host.js";

window.results = [];
window.addEventListener("message", (event) => { if (event.data?.redteam) window.results.push({ ...event.data.redteam, from: event.source === window.control?.contentWindow ? "control" : "part" }); });
window.run = (attack, control) => {
  const part = makeCardHtml({ emit: (name, data) => window.results.push({ name: "host:" + name, detail: JSON.stringify(data) }), setSize: () => {} });
  document.body.append(part.element);
  part.setProp("height", 300);
  part.setProp("htmlPage", cardHtmlPage({ background: "#fff", foreground: "#111", muted: "#666", card: "#fff", primary: "#111", border: "#ddd", font: "system-ui" }));
  part.setProp("html", attack);
  if (control) {
    const frame = document.createElement("iframe");
    frame.srcdoc = attack;
    window.control = frame;
    document.body.append(frame);
  }
};
