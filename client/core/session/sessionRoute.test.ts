// @ts-nocheck
import { describe, expect, test } from "bun:test";
import {
  defaultInterfaceRenderModeForKind,
  resolveInterfaceRenderMode,
  resolveTerminalRouteWorker,
  supportsChatInterface,
} from "./sessionRoute";
import { presentWorker } from "../sessions/workerPresentation";

describe("supportsChatInterface", () => {
  test("Claude is eligible for Open Chat / Open terminal like other structured agents", () => {
    expect(supportsChatInterface("claude")).toBe(true);
    expect(supportsChatInterface("codex")).toBe(true);
    expect(supportsChatInterface("grok")).toBe(true);
    expect(supportsChatInterface("pi")).toBe(true);
    expect(supportsChatInterface("opencode")).toBe(true);
  });

  test("generic provider is eligible through structured-events capability", () => {
    expect(supportsChatInterface("terminal", { structured_events: true })).toBe(
      true,
    );
    expect(
      supportsChatInterface("future-provider", { structured_events: true }),
    ).toBe(true);
    expect(
      supportsChatInterface("future-provider", { structured_events: false }),
    ).toBe(false);
  });
});

describe("defaultInterfaceRenderModeForKind", () => {
  test("structured chat agents default to chat", () => {
    for (const kind of ["claude", "codex", "grok"] as const) {
      expect(defaultInterfaceRenderModeForKind(kind)).toBe("chat");
    }
  });

  test("plain terminal defaults to terminal", () => {
    expect(defaultInterfaceRenderModeForKind("terminal")).toBe("terminal");
    expect(defaultInterfaceRenderModeForKind("dsh")).toBe("terminal");
  });

});

describe("resolveInterfaceRenderMode", () => {
  test("structured providers default to chat when unset", () => {
    for (const kind of ["claude", "codex", "grok"] as const) {
      expect(
        resolveInterfaceRenderMode({
          kind,
          sessionKey: `server:${kind}-1`,
          storedModes: {},
        }),
      ).toBe("chat");
    }
  });

  test("persisted terminal override wins over chat default", () => {
    const sessionKey = "server:claude-1";
    expect(
      resolveInterfaceRenderMode({
        kind: "claude",
        sessionKey,
        storedModes: { [sessionKey]: "terminal" },
      }),
    ).toBe("terminal");
  });

  test("persisted chat preference remains authoritative", () => {
    const sessionKey = "server:shell-1";
    expect(
      resolveInterfaceRenderMode({
        kind: "terminal",
        sessionKey,
        storedModes: { [sessionKey]: "chat" },
      }),
    ).toBe("chat");
  });
});

describe("resolveTerminalRouteWorker", () => {
  test("Brain's hidden host keeps what it runs: its provider gives its mark and type label", () => {
    const worker = resolveTerminalRouteWorker({
      routeSessionHint: {},
      sessionKey: "s1:brain-host",
      serverId: "s1",
      workerId: "brain-host",
      brainHostWorker: { id: "brain-host", name: "Brain", status: "running", provider: "claude", cwd: "/home/me/brain", command: "claude" },
      brainHostServerId: "s1",
    });
    expect(worker?.provider).toBe("claude");
    expect(presentWorker(worker).typeLabel).toBe("Claude Code");
  });

  test("the tap's hint stands in until the list has the Session, and not again once it left it", () => {
    const route = { routeSessionHint: { name: "deploy", cwd: "/home/me/mewla", command: "claude" }, sessionKey: "s1:w1", serverId: "s1", workerId: "w1" };
    expect(resolveTerminalRouteWorker(route)?.name).toBe("deploy");
    expect(resolveTerminalRouteWorker({ ...route, leftList: true })).toBeUndefined();
  });
});
