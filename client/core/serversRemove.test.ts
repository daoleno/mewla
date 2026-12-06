import { describe, expect, test } from "bun:test";
import { installMemoryPlatform } from "./testing/memoryPlatform";
import { getServers, removeServer, saveServer, SERVER_SCOPED_KEYS } from "./servers";

// A computer removed takes what the phone kept of it: Brain's last messages are its content (craft wave-5 designer veto).
describe("removing a computer", () => {
  test("forgets its kept Brain thread and messages, and only its own", async () => {
    const { storage } = installMemoryPlatform();
    const desk = await saveServer({ name: "Desk", url: "ws://127.0.0.1:1/ws", daemonId: "a".repeat(64), daemonPublicKey: "b".repeat(64) });
    const lab = await saveServer({ name: "Lab", url: "ws://127.0.0.1:2/ws", daemonId: "c".repeat(64), daemonPublicKey: "d".repeat(64) });
    for (const id of [desk.id, lab.id]) {
      for (const prefix of Object.values(SERVER_SCOPED_KEYS)) await storage.setItem(prefix + id, "{}");
    }
    await removeServer(desk.id);
    expect((await getServers()).map((server) => server.id)).toEqual([lab.id]);
    for (const prefix of Object.values(SERVER_SCOPED_KEYS)) {
      expect(await storage.getItem(prefix + desk.id)).toBeNull();
      expect(await storage.getItem(prefix + lab.id)).toBe("{}");
    }
  });
});
