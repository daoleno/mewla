import { describe, expect, test } from "nsh/test";
// @ts-expect-error: the page host is plain browser JavaScript (nsh.json web.host), without types.
import { cardFramePage, cardHostMessage } from "./host.js";

// An agent's card in a browser runs in a sandboxed frame (host.js `mewla.genuiCard`). The card can post whatever its
// frame can, so the page takes nothing from it but the four genui.* messages, in their shapes.
describe("a card's frame in the browser", () => {
  test("its document allows no connection, no frame, no form, and scripts only from the page's origin", () => {
    const page = cardFramePage("http://127.0.0.1:9876") as string;
    const policy = /http-equiv="Content-Security-Policy" content="([^"]*)"/.exec(page)?.[1] ?? "";
    const directives = Object.fromEntries(policy.split(";").map((d) => d.trim().split(/\s+/)).map(([name, ...values]) => [name, values.join(" ")]));
    expect(directives["default-src"]).toBe("'none'");
    expect(directives["connect-src"]).toBe("'none'");
    expect(directives["frame-src"]).toBe("'none'");
    expect(directives["worker-src"]).toBe("'none'");
    expect(directives["form-action"]).toBe("'none'");
    expect(directives["img-src"]).toBe("data: blob:");
    expect(directives["script-src"]).toBe("http://127.0.0.1:9876 blob: 'unsafe-inline' 'wasm-unsafe-eval'");
    expect(page).toContain('<script src="http://127.0.0.1:9876/card/frame.js"></script>');
  });

  test("only the card's genui.* messages reach the app, in their shapes", () => {
    const host = (name: string, args: unknown) => cardHostMessage({ type: "host", name, args });
    expect(host("genui.size", { height: 180.4 })).toEqual({ event: "size", data: { height: 181 } });
    expect(host("genui.size", { height: 1e9 })).toEqual({ event: "size", data: { height: 4000 } });
    expect(host("genui.size", { height: -1 })).toBe(null);
    expect(host("genui.size", { height: "tall" })).toBe(null);
    expect(host("genui.send", { label: "x".repeat(500), context: { people: 3 } })).toEqual({ event: "send", data: { label: "x".repeat(200), context: { people: 3 } } });
    expect(host("genui.send", { label: "Go", context: [1] })).toEqual({ event: "send", data: { label: "Go", context: {} } });
    expect(host("genui.state", { state: { rate: 5 } })).toEqual({ event: "state", data: { state: { rate: 5 } } });
    expect(host("genui.state", { state: "x" })).toBe(null);
    expect(host("genui.error", { message: "boom" })).toEqual({ failed: "boom" });
    expect(cardHostMessage({ type: "failed", message: "no runtime" })).toEqual({ failed: "no runtime" });
    // Nothing else of the app's host, whatever the card claims.
    for (const name of ["secure.get", "files.upload", "app.origin", "web.setLocation", "genui.other"]) expect(host(name, {})).toBe(null);
    for (const message of [null, "genui.send", { type: "start" }, { type: "loaded" }, { type: "call", name: "secure.get" }]) expect(cardHostMessage(message)).toBe(null);
  });
});
