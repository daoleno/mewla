import { cleanup, effect, platform, untracked, windowSize } from "nsh";
import type { Box } from "../../core/chat/holdLayout";
import { inFront } from "../kit/inFront";
import { agentDisplays, displayOfWorker, standbyGiven } from "../screenfloat/agentDisplays";
import { current, networkAvailable, networkGeneration } from "../session";
import { agentView, reserved } from "./open";

// One mounted WebView. Measuring the card matters: virtualized chats also
// mount rows the person cannot see. Do not prepare a hidden or stale entry.

let serial = 0;

export function reserveCard(worker: () => string, place: () => Promise<Box | null>): void {
  if (platform.os !== "ios" && platform.os !== "android") return;
  const slot = ++serial;
  let spent = false;
  let expiry: ReturnType<typeof setTimeout> | undefined;
  const drop = () => {
    clearTimeout(expiry);
    if (untracked(reserved)?.slot === slot) reserved.set(null);
  };
  effect(() => {
    const id = worker();
    const server = current()?.id;
    const network = networkGeneration();
    const active = agentView();
    const display = displayOfWorker(agentDisplays(), id);
    if (!inFront() || !networkAvailable() || !server || !standbyGiven() || !display || display.stopped || display.blank || display.front) {
      drop();
      return;
    }
    if (active) {
      if (active.slot !== slot) drop();
      else {
        spent = true;
        clearTimeout(expiry);
      }
      return;
    }
    let gone = false;
    let timer: ReturnType<typeof setTimeout>;
    const check = async () => {
      const box = await place().catch(() => null);
      if (gone || untracked(current)?.id !== server || untracked(networkGeneration) !== network || untracked(agentView)) return;
      const { width, height } = untracked(windowSize);
      if (!box || box.width <= 0 || box.height <= 0 || box.x >= width || box.y >= height || box.x + box.width <= 0 || box.y + box.height <= 0) {
        drop();
        spent = false;
      } else if (!untracked(reserved) && !spent) {
        reserved.set({ slot, server, network, worker: id, run: 0, pressedAt: 0, title: "", still: null, live: true, from: null, place });
      }
      timer = setTimeout(check, 300);
    };
    void check();
    return () => { gone = true; clearTimeout(timer); };
  });
  effect(() => {
    const s = reserved();
    if (s?.slot !== slot) return;
    if (s.network !== networkGeneration() || s.server !== current()?.id || s.worker !== worker() || !inFront()) {
      drop();
      return;
    }
    if (agentView()) return;
    if (spent) {
      expiry = setTimeout(drop, 5_000);
      return () => clearTimeout(expiry);
    }
  });
  // Dispose the claim on unmount, including while a measurement is pending.
  cleanup(drop);
}
