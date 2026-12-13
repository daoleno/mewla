// Test only: the scripted computer (testing/fakeDaemon.ts) with a hand on its answers. A
// test holds, fails or lets go of one request type by `app.host.send("app.heldComputer", {...})`; the computer's own
// answer is computed when it goes (late), from its state then. Every request still goes over the app's socket and
// comes back through its own reply mapping; nothing here moves a page.
//
// It also keeps the daemon's contract where the scripted computer does not: `brain_session_works` names at most
// SessionWorksMax Sessions per call (daemon/brain/session_works.go), the rest are not named.
import { host } from "nsh";
import { FakeDaemon } from "../../testing/fakeDaemon";

type Frame = { type: string; request_id?: string } & Record<string, unknown>;
type Rule = { mode: "hold" | "fail"; times: number; code?: string; message?: string };
type Command =
  | { op: "hold" | "fail"; type: string; times?: number; code?: string; message?: string }
  | { op: "release"; type?: string; reverse?: boolean; fail?: { code?: string; message?: string } }
  | { op: "clear" };

/** daemon/brain/session_works.go SessionWorksMax. */
export const SESSION_WORKS_MAX = 200;

const rules = new Map<string, Rule>();
const held: { type: string; go: (fail?: { code?: string; message?: string }) => void }[] = [];

type Proto = {
  receive(socket: unknown, frame: Frame): void;
  to(socket: unknown, frame: Frame): void;
};
const proto = FakeDaemon.prototype as unknown as Proto;
const receive = proto.receive;
let installed = false;

/** What the hand did, as a frame of its own on the host post the scripted computer already makes (`app.testFrame`,
 * type `held:<what>`): a test reads it from `app.host.posts()`. */
function mark(what: string, data: Record<string, unknown>): void {
  host.post("app.testFrame", { type: `held:${what}`, ...data });
}

function failWith(self: Proto, socket: unknown, frame: Frame, fail: { code?: string; message?: string }): void {
  self.to.call(self, socket, { type: "error", request_id: frame.request_id, ...(fail.code ? { code: fail.code } : {}), message: fail.message ?? "failed" });
}

/** Puts the hand on the scripted computer's answers (once; called by HeldComputerApp.tsx). */
export function installHolds(): void {
  if (installed) return;
  installed = true;
  proto.receive = holdingReceive;
  host.on<Command>("app.heldComputer", command);
}

function holdingReceive(this: Proto, socket: unknown, frame: Frame): void {
  if (frame.type === "brain_session_works" && Array.isArray(frame.session_ids) && frame.session_ids.length > SESSION_WORKS_MAX) {
    mark("capped", { asked: frame.session_ids.length });
    frame = { ...frame, session_ids: frame.session_ids.slice(0, SESSION_WORKS_MAX) };
  }
  const rule = rules.get(frame.type);
  if (rule && rule.times !== 0) {
    if (rule.times > 0) rule.times -= 1;
    if (rule.mode === "fail") {
      mark("failed", { of: frame.type });
      return failWith(this, socket, frame, rule);
    }
    mark("held", { of: frame.type });
    held.push({ type: frame.type, go: (fail) => (fail ? failWith(this, socket, frame, fail) : receive.call(this, socket, frame)) });
    return;
  }
  return receive.call(this, socket, frame);
}

function command(command: Command): void {
  if (command.op === "clear") {
    rules.clear();
    return;
  }
  if (command.op === "release") {
    if (command.type) rules.delete(command.type);
    else rules.clear();
    const go = held.filter((h) => !command.type || h.type === command.type);
    for (const h of go) held.splice(held.indexOf(h), 1);
    (command.reverse ? go.reverse() : go).forEach((h) => h.go(command.fail));
    mark("released", { count: go.length });
    return;
  }
  rules.set(command.type, { mode: command.op, times: command.times ?? -1, code: command.code, message: command.message });
}
