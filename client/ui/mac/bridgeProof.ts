import { host } from "nsh";

/**
 * Mewla Dev's proof of the guide's bridge as the app calls it (devScript.bridge, permission-guide-walk.sh 7c): the real
 * `app.permissionGuide` entry of the host (client/macos main.rs → permission_flow::route), every call and its raw reply
 * logged for the walk to judge. Accessibility, whose row a CI Mac has switched off from the start, so nothing is asked
 * of macOS: two guides for the same permission (A, then B), a late given for A (B's panel stays), invalid calls (an
 * error each, B's panel stays), B's help opened by the walk on the panel (its status says so), given for B (its panel
 * goes), then a third guide closed by its own id. No grant is given, nothing is reset: `given` is only the app's word
 * that the daemon reads it so.
 */
export async function bridgeProof(): Promise<void> {
  const call = async (data: unknown): Promise<{ ok: boolean; value: unknown }> => {
    try {
      return { ok: true, value: await host.call("app.permissionGuide", data) };
    } catch (error) {
      return { ok: false, value: error instanceof Error ? error.message : String(error) };
    }
  };
  const said = (step: string, data: unknown, reply: { ok: boolean; value: unknown }) =>
    console.log(`dev script: bridge ${step} ${JSON.stringify(data)} -> ${reply.ok ? "reply" : "error"} ${JSON.stringify(reply.value ?? null)}`);
  const logged = async (step: string, data: unknown) => {
    const reply = await call(data);
    said(step, data, reply);
    return reply;
  };
  const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
  const stateOf = (value: unknown) => (value && typeof value === "object" ? (value as Record<string, unknown>) : {});
  const until = async (id: number, ok: (status: Record<string, unknown>) => boolean, ms: number) => {
    for (let waited = 0; waited <= ms; waited += 500) {
      if (ok(stateOf((await call({ guide: id })).value))) return true;
      await sleep(500);
    }
    return false;
  };
  const ask = async (name: string) => {
    const id = stateOf((await logged(`ask ${name}`, { permission: "accessibility" })).value).guide;
    if (typeof id !== "number") throw new Error(`no guide id for ${name}`);
    await until(id, (status) => status.state === "shown", 20_000);
    return id;
  };
  try {
    const a = await ask("A");
    await logged("status A", { guide: a });
    const b = await ask("B");
    await logged("status A after B", { guide: a });
    await logged("status B", { guide: b });
    // A's given, late: before the bridge's fix it was read as a status (the reply was A's state) and nothing else.
    await logged("late given A", { given: "accessibility", guide: a });
    await sleep(1_500);
    await logged("status B after late given A", { guide: b });
    // Nothing invalid or unknown closes B's panel, asks for a status or resets.
    for (const data of [{ given: "chrome", guide: b }, { close: String(b) }, { guide: String(b) }, { reset: "accessibility" }, { given: 3 }, null]) {
      await logged("invalid", data);
    }
    await sleep(1_500);
    await logged("status B after invalid", { guide: b });
    // The walk presses the panel's Can't find Mewla? (Mewla's own button): the status says the help is open.
    console.log("dev script: bridge waiting for help");
    await until(b, (status) => status.help === true, 30_000);
    await logged("status B with help", { guide: b });
    await logged("given B", { given: "accessibility", guide: b });
    await until(b, (status) => status.state !== "shown", 10_000);
    await logged("status B after given B", { guide: b });
    const c = await ask("C");
    await logged("close C", { close: c });
    await until(c, (status) => status.state !== "shown", 10_000);
    await logged("status C after close C", { guide: c });
    console.log("dev script: bridge done");
  } catch (error) {
    console.log(`dev script: bridge failed ${error instanceof Error ? error.message : String(error)}`);
  }
}
