import { describe, expect, test } from "bun:test";
import { canSwitch, computerEntry, loadOfReading, loadTiles, serverKey, twinTags } from "./reach";
import { normalizeResourceTelemetry } from "../resources/resourceTelemetry";
import dashboard from "../resources/fixtures/dashboard-v2.json";
import type { ComputersView } from "./computers";
import type { StoredServer } from "../storedServerContract";

const GB = 1024 ** 3;
const server = (id: string, name: string, daemonId?: string) => ({ id, name, url: `ws://${id}`, daemonId, daemonPublicKey: "k" + id }) as unknown as StoredServer;
const MINI = "1".repeat(64);
const MINI2 = "2".repeat(64);
const view: ComputersView = { openRequests: 0, computers: [{ daemonId: MINI, name: "Lab-Mini", online: true }, { daemonId: MINI2, name: "Lab-Mini", online: false }, { daemonId: "3".repeat(64), name: "laptop", online: true }] };
const servers = [server("s1", "desk", "a".repeat(64)), server("s3", "laptop", "3".repeat(64)), server("s4", "old box")];

describe("One computer, one entry, whatever way it is reached", () => {
  test("each reach is named from what the app knows, keyed by daemon id and never by name", () => {
    const entry = (key: string) => computerEntry(key, { servers, currentId: "s1", view });
    expect(entry("a".repeat(64))?.reach).toBe("current");
    expect(entry("3".repeat(64))?.reach).toBe("both");
    expect(entry("server:s4")?.reach).toBe("direct");
    // Two Minis with one name stay two computers.
    expect(entry(MINI)).toMatchObject({ reach: "via", name: "Lab-Mini", peer: { online: true } });
    expect(entry(MINI2)).toMatchObject({ reach: "via", name: "Lab-Mini", peer: { online: false } });
    expect(computerEntry("server:s4", { servers, currentId: "s1", view, checks: { s4: { state: "unpaired" } } })?.reach).toBe("none");
    expect(entry("9".repeat(64))).toBeUndefined();
    expect(serverKey(servers[2]!)).toBe("server:s4");
  });

  test("only a computer paired with this app switches in one tap", () => {
    expect(["current", "direct", "via", "both", "none"].filter((r) => canSwitch(r as never))).toEqual(["direct", "both"]);
  });
});

describe("A computer's load", () => {
  // A Mini's Disk said "236 GB free" while its bar filled by the space in use.
  const load = { sampledAt: 0, load1: 1.2, cores: 18, cpuPercent: 3, memoryTotal: 64 * GB, memoryUsed: 18.5 * GB, diskTotal: 926 * GB, diskFree: 236 * GB };
  test("each tile's value is its bar: the share in use, with the amounts under it", () => {
    expect(loadTiles(load)).toEqual([
      { label: "CPU", value: "3%", detail: "Load 1.2 · 18 cores", share: 0.03 },
      { label: "Memory", value: "29%", detail: "18.5 GB of 64 GB", share: 18.5 / 64 },
      { label: "Disk", value: "75%", detail: "236 GB free of 926 GB", share: 690 / 926 },
    ]);
  });

  test("what it did not say is a dash, never a made-up figure", () => {
    expect(loadTiles({ sampledAt: 0, load1: 0.5 }).map((t) => t.value)).toEqual(["—", "—", "—"]);
  });

  test("the computer in use's own reading gives the same three tiles", () => {
    expect(loadTiles(loadOfReading(normalizeResourceTelemetry(dashboard)!))).toEqual([
      { label: "CPU", value: "72%", detail: "Load 11.4 · 8 cores", share: 72.4 / 100 },
      // In use as its Resources page counts it: all but what is available.
      { label: "Memory", value: "84%", detail: "27 GB of 32 GB", share: 27 / 32 },
      { label: "Disk", value: "72%", detail: "145 GB free of 512 GB", share: 367 / 512 },
    ]);
  });
});

describe("Two computers of one name", () => {
  test("are told apart by the start of their daemon ids; a computer listed twice (paired and reached) is one", () => {
    const one = "877bccb45cde" + "0".repeat(52);
    const two = "73589135edbe" + "0".repeat(52);
    expect(twinTags([
      { key: one, name: "Lab-Mini", daemonId: one },
      { key: two, name: "lab-mini ", daemonId: two },
      { key: one, name: "Lab-Mini", daemonId: one },
      { key: "d", name: "Desk", daemonId: "d".repeat(64) },
    ])).toEqual({ [one]: "ID 877bcc", [two]: "ID 735891" });
    expect(twinTags([{ key: one, name: "Lab-Mini", daemonId: one }, { key: "d", name: "Desk", daemonId: "d".repeat(64) }])).toEqual({});
  });
});
