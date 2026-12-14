import { isThisMac } from "../../mac/local";
import { guidePermission, guidesHere, useGuideScope } from "../../mac/permissionGuide";
import { guideLine, remoteGuideLine } from "../../../core/mac/permissionGuide";
import { Clipboard, cleanup, effect, signal, Text, untracked, View } from "nsh";
import { bounded, NoAnswer } from "../../../core/motion/wait";
import { failureText } from "../../../core/more/daemon";
import { serverAddressForDisplay, serverAddressProblem, setServerAutoConnect, updateServer, type StoredServer } from "../../../core/servers";
import {
  changeAgentUse,
  getAgentUse,
  getDaemonUpdate,
  installDaemonUpdate,
  MIN_COMPUTER_VERSION,
  type AgentUseStatus,
  type DaemonUpdateStatus,
} from "../../../core/settings/computer";
import { getComputerRules, setComputerRules } from "../../../core/settings/computerTeam";
import { computerProblems, computerProblemsMayChange, computerUpdateProblem, type ComputerAction, type ComputerProblem } from "../../../core/settings/computerModel";
import { issueCardDetail } from "../../../core/settings/connectionIssue";
import { effectiveMinComputerVersion } from "../../../core/update/version";
import manifest from "../../nsh.json";
import { confirmDestructive, EmptyState, Field, Notice, Page, PillButton, Row, Section, Spinner, SwitchRow } from "../../kit/kit";
import { tile } from "../../kit/RowTile";
import type { PageNav } from "../routes";
import { connection, current, resumeConnection, servers, switches, switchTo, transportPath } from "../../session";
import { checkAgain, openSettingsAfterRestart, restartAndFollow, triedFor } from "../../computer/restartTries";
import { permissionName } from "../../../core/computer/needsFixing";
import { linkPathText } from "../../../core/link/directAddresses";
import { switchName } from "../../computer/computers";
import {
  apartNames,
  askUse,
  notUsing,
  sayYes,
  waitingUse,
  waitingWith,
  yesFailure,
  checks,
  currentConnectionIssue,
  forgetConnectionIssue,
  probeComputer,
  reloadServers,
  removeComputer,
  removedNotice,
  statusWord,
} from "./computers";

/** One computer: whether it answers, what agents may use there, its name and address, and removing it. */
export function Computer(props: { id: string; nav: PageNav; onPair: () => void }) {
  const server = () => servers().find((s) => s.id === props.id) ?? null;
  const agentUse = signal<AgentUseStatus | null>(null);
  const guides = useGuideScope();
  const update = signal<DaemonUpdateStatus | null>(null);
  const busy = signal("");
  const notes = signal<Record<string, string>>({});
  /** What a step that left the page said (the removal's computers that did not answer, a save that failed). */
  const notice = signal<{ title: string; detail: string } | null>(null);
  const name = signal(server()?.name ?? "");
  const address = signal(server() ? serverAddressForDisplay(server()!.url) : "");
  /** The computer's own rules as it holds them (null until read), and what is typed. */
  const rules = signal<string | null>(null);
  const rulesTyped = signal("");

  const isCurrent = () => current()?.id === props.id;
  const reachable = () => (isCurrent() && connection() === "connected") || checks()[props.id]?.state === "online";
  // What a note is about, when it is about one permission (Allow's guide or its line): shown only while the computer
  // still names that one (an answer naming the next, the first given meanwhile: REVIEW-3fe96a989).
  const about = signal<Record<string, string>>({});
  const note = (key: string, text: string, permission = "") => {
    notes.set({ ...notes(), [key]: text });
    about.set({ ...about(), [key]: permission });
  };
  const said = (key: string) => {
    const text = notes()[key];
    const of = about()[key];
    return text && (!of || of === agentUse()?.computer?.permission) ? text : "";
  };

  // A computer that is gone (removed here or elsewhere, or a stale link) leaves for Settings.
  let left = false;
  const leave = () => {
    if (left) return;
    left = true;
    props.nav.pop();
  };
  effect(() => {
    if (!server()) untracked(leave);
  });

  // The name a computer reports, adopted here or in Settings, shows in the field.
  let shownName = untracked(() => server()?.name ?? "");
  effect(() => {
    const next = server()?.name ?? "";
    untracked(() => {
      if (next !== shownName && name() === shownName) name.set(next);
      shownName = next;
    });
  });

  let agentTimer: ReturnType<typeof setInterval> | null = null;
  let updateTimer: ReturnType<typeof setInterval> | null = null;
  const stopTimers = () => {
    if (agentTimer) clearInterval(agentTimer);
    if (updateTimer) clearInterval(updateTimer);
    agentTimer = updateTimer = null;
  };
  cleanup(stopTimers);

  // A missed look while the page polls keeps what it last showed; with nothing shown yet, it says why.
  const readAgentUse = (s: StoredServer) =>
    getAgentUse(s)
      .then((v) => {
        agentUse.set(v);
        if (notes()["agent-use-load"]) note("agent-use-load", "");
      })
      .catch((error: unknown) => {
        if (!agentUse()) note("agent-use-load", failureText(error, "That didn't finish"));
      });
  const readUpdate = (s: StoredServer) => getDaemonUpdate(s).then((v) => update.set(v)).catch(() => {});

  // Ask the computer itself, current or not: one not in use is not offline until it fails to answer.
  void untracked(async () => {
    const s = server();
    if (s) await probeComputer(s);
  });

  // Read what the computer reports once it answers; keep reading while it can change.
  effect(() => {
    const s = server();
    stopTimers();
    if (!s || !reachable()) return;
    untracked(() => {
      void readAgentUse(s);
      void readUpdate(s);
      if (rules() === null) void getComputerRules(s).then((v) => { rules.set(v); rulesTyped.set(v); }).catch(() => {});
    });
  });
  effect(() => {
    const s = server();
    if (agentTimer) clearInterval(agentTimer);
    agentTimer = s && reachable() && computerProblemsMayChange(agentUse()) ? setInterval(() => void readAgentUse(s), 5_000) : null;
  });
  effect(() => {
    const s = server();
    if (updateTimer) clearInterval(updateTimer);
    updateTimer = s && reachable() && update()?.updating ? setInterval(() => void readUpdate(s), 3_000) : null;
  });

  async function act(key: string, work: () => Promise<void>): Promise<void> {
    if (busy()) return;
    busy.set(key);
    note(key, "");
    try {
      // No endless wait (SPEC §16.4 Settings actions): at `wait.fail` its line says so, in ink, and it can be tried again.
      await bounded(work());
    } catch (error) {
      note(key, error instanceof NoAnswer ? `${server()?.name || "Your computer"} didn't answer` : failureText(error, "That didn't finish"));
    } finally {
      busy.set("");
    }
  }

  /** Asks the person whether `user` may use `used`, and on a yes tells `used`; `other` names the row. */
  async function answer(user: StoredServer, used: StoredServer, other: StoredServer): Promise<void> {
    if (await askUse(user, used)) await act(`yes:${other.id}`, () => sayYes(user, used));
  }

  function perform(problem: ComputerProblem, does: ComputerAction): void {
    const s = server();
    if (!s) return;
    if (does.kind === "update") {
      return void act(problem.key, async () => {
        const next = await installDaemonUpdate(s);
        update.set({ ...next, updating: true });
      });
    }
    if (does.kind === "restart_mewla" || does.kind === "recheck_restart" || does.kind === "restart_settings") {
      const permission = untracked(agentUse)?.computer?.permission ?? "screen_recording";
      const at = untracked(switches);
      // This page, for this computer, with no switch since (REVIEW-919a184d9: nothing late written after one).
      const still = () => guides.alive !== false && untracked(switches) === at && server()?.id === s.id;
      if (does.kind === "recheck_restart") return void act(problem.key, async () => {
        const next = await checkAgain(s, permission, still);
        if (still()) agentUse.set(next);
      });
      // Still waiting after a restart: System Settings on that list, opened by the computer's daemon (this Mac's too).
      if (does.kind === "restart_settings") return void act(problem.key, async () => {
        const next = await openSettingsAfterRestart(s, does.permission, still);
        if (still()) agentUse.set(next);
      });
      // The person's press, as Privacy & access's Restart Mewla: the computer restarts in place, Sessions keep running.
      // Followed to what it did, its button waiting meanwhile (its own bound, longer than a Settings action's).
      if (busy()) return;
      const name = permissionName(permission);
      busy.set(problem.key);
      note(problem.key, "Restarting Mewla…");
      void restartAndFollow(s, permission, still, () => still() && note(problem.key, `Mewla is back. Reading ${name}…`)).then((result) => {
        if (!still()) return;
        // Joined to another permission's restart (stale while here): the row reads again.
        if (result.end === "stale") return void (note(problem.key, ""), readAgentUse(s));
        if (result.status) agentUse.set(result.status);
        else void readAgentUse(s);
        note(problem.key, result.end === "changed" && result.back ? `Mewla restarted, and macOS doesn't count ${name} for it.` : "");
      }).finally(() => busy.set(""));
      return;
    }
    if (does.kind === "paste_key") {
      return void act(problem.key, async () => {
        const key = (await Clipboard.readText()).trim();
        if (!key) throw new Error("Copy the key the extension shows, then tap Paste key.");
        agentUse.set(await changeAgentUse(s, { key }));
      });
    }
    // A permission on this Mac: the host's guide (macOS's own request first, else System Settings with the panel).
    const permission = untracked(agentUse)?.computer?.permission;
    if (does.fix === "open_settings" && guidesHere(s, permission)) {
      return void act(problem.key, async () => {
        const guided = await guidePermission(s, permission, {
          scope: guides,
          onLine: (line) => note(problem.key, line, permission),
          onGiven: (given) => {
            agentUse.set(given);
            note(problem.key, "");
          },
        });
        if (!guided.current) return;
        agentUse.set(guided.status);
        note(problem.key, guideLine(guided.answer, permission), permission);
      });
    }
    void act(problem.key, async () => {
      // Allow on another computer: its daemon opens the list of the permission pressed for, named.
      const next = await changeAgentUse(s, does.fix === "open_settings" && permission ? { fix: "open_settings", permission } : { fix: does.fix });
      agentUse.set(next);
      const where = s.name || "the computer";
      // A Mac with Accessibility adds it itself: the row says so.
      if (does.fix === "install_extension" && next.browser.state === "no_extension") note(problem.key, `Load the Mewla folder in Chrome on ${where}: Developer mode, then Load unpacked.`);
      if (does.fix === "open_settings") note(problem.key, remoteGuideLine(where), permission);
    });
  }

  /** Try again / Connect: this phone connects to it again, now. */
  function reconnect(): void {
    void setServerAutoConnect(props.id, true);
    forgetConnectionIssue();
    resumeConnection();
  }

  async function saveName(): Promise<void> {
    const s = server();
    const next = name().trim();
    if (!s || !next || next === s.name) return name.set(s?.name ?? "");
    try {
      await updateServer(s.id, { name: next });
      await reloadServers();
    } catch (error) {
      name.set(s.name);
      notice.set({ title: "Check the address", detail: failureText(error, "The computer could not be saved.") });
    }
  }

  async function saveRules(): Promise<void> {
    const s = server();
    const next = rulesTyped().trim();
    if (!s || rules() === null || next === rules()) return;
    try {
      const saved = await setComputerRules(s, next);
      rules.set(saved);
      rulesTyped.set(saved);
      note("rules", "");
    } catch (error) {
      note("rules", failureText(error, "The rules were not saved."));
    }
  }

  async function saveAddress(): Promise<void> {
    const s = server();
    const next = address().trim();
    if (!s || next === serverAddressForDisplay(s.url)) return;
    const issue = serverAddressProblem(next);
    if (issue) {
      notice.set({ title: "Check the address", detail: issue });
      return;
    }
    notice.set(null);
    let saved: StoredServer | null;
    try {
      saved = await updateServer(s.id, { url: next });
    } catch (error) {
      notice.set({ title: "Check the address", detail: failureText(error, "The address could not be saved.") });
      return;
    }
    await reloadServers();
    if (saved) address.set(serverAddressForDisplay(saved.url));
    if (saved && isCurrent()) {
      // The person moved the computer they use: connect to it where it is now.
      await setServerAutoConnect(saved.id, true);
      forgetConnectionIssue();
      switchTo(servers().find((x) => x.id === s.id) ?? saved);
    }
  }

  async function remove(): Promise<void> {
    const s = server();
    if (!s || busy() || isThisMac(s)) return;
    const yes = await confirmDestructive(`Remove ${s.name || "this computer"}?`, "This phone and your other computers forget it. Its Sessions stay there. Pair again to bring it back.", "Remove");
    if (!yes) return;
    busy.set("remove");
    try {
      const missed = await removeComputer(s);
      // The page leaves; what did not answer is said where the person lands.
      if (missed) removedNotice.set(missed);
      leave();
    } finally {
      busy.set("");
    }
  }

  const problems = (): ComputerProblem[] => {
    const s = server();
    const own = reachable()
      ? [computerUpdateProblem(update(), effectiveMinComputerVersion(MIN_COMPUTER_VERSION, manifest.version)),
        ...computerProblems(agentUse(), s ? { tried: triedFor(s, agentUse()?.computer?.permission, agentUse()), thisMac: isThisMac(s), where: s.name ? switchName(s) : "this computer" } : undefined)]
      : [];
    const apart = s ? apartNames(s).map((other, at) => ({ key: `apart:${at}:${other}`, text: `Can't reach ${other}. Give one of them a Tailscale or HTTPS address.` })) : [];
    return [...own.filter((p): p is ComputerProblem => Boolean(p)), ...apart];
  };

  /** The one thing wrong with the connection, and its one way out. */
  const connectionProblem = () => {
    const s = server();
    if (!s) return null;
    const word = statusWord(s);
    if (word === "Pair again") return { testID: "computer-pair-again", title: "This computer no longer knows this phone.", detail: undefined, action: "Pair again", onAction: props.onPair };
    const issue = isCurrent() ? currentConnectionIssue() : null;
    if (issue) return { testID: "computer-issue", title: issue.title, detail: issueCardDetail(issue), action: "Try again", onAction: reconnect };
    if (word === "Not connected" || word === "Can't connect") return { testID: "computer-connect", title: "Not connected", detail: undefined, action: "Connect", onAction: reconnect };
    return null;
  };

  return (
    <Page display title={server()?.name || "Computer"} testID="computer">
      <If when={!server()} else={<View>
          <If when={notice()}><Notice testID="computer-notice" tone="failed" title={notice()!.title} detail={notice()!.detail} /></If>
          <If when={connectionProblem()}><Notice
              testID={connectionProblem()!.testID}
              title={connectionProblem()!.title}
              detail={connectionProblem()!.detail}
              action={connectionProblem()!.action}
              onAction={busy() ? undefined : connectionProblem()!.onAction}
            /></If>

          <Section footer={notes()["agent-use-load"] && !agentUse() ? notes()["agent-use-load"] : undefined}>
            <SwitchRow
              testID="agent-use"
              title="Agents can use this computer"
              checked={agentUse()?.enabled ?? true}
              disabled={!reachable() || !agentUse() || Boolean(busy())}
              busy={busy() === "agent-use"}
              onChange={(enabled) => void act("agent-use", async () => agentUse.set(await changeAgentUse(server()!, { enabled })))}
            />
            {/* Kept by key across the 5 s readings: a press as one arrives acts on the row as it is then, never on a
                button that reading replaced (REVIEW-3fe96a989 2, as the computer page). */}
            <Each of={problems()} key={(problem: ComputerProblem) => problem.key}>{(problem: () => ComputerProblem) => (
              <View>
                <Row
                  title={problem().text}
                  trailing={<If when={problem().action && reachable()}><PillButton title={problem().action!.label} busy={busy() === problem().key} disabled={Boolean(busy())} onPress={() => perform(problem(), problem().action!.does)} /></If>}
                />
                <If when={said(problem().key) || problem().note}><View class="px-4 pb-3"><Text class="text-sub text-muted-foreground" android={{ accessibilityLiveRegion: "polite" }}>{said(problem().key) || problem().note}</Text></View></If>
              </View>
            )}</Each>
            {(server() ? waitingWith(server()!) : []).map((other) => (
              <View>
                <Row
                  testID={`computer-waiting-${other.id}`}
                  title={`Paired with ${other.name} · waiting for your yes`}
                  trailing={<PillButton title="Answer" busy={busy() === `yes:${other.id}`} disabled={Boolean(busy())} onPress={() => void answer(...waitingUse(server()!, other), other)} />}
                />
                <If when={notes()[`yes:${other.id}`] || yesFailure(server()!, other)}><View class="px-4 pb-3"><Text class="text-sub text-muted-foreground" android={{ accessibilityLiveRegion: "polite" }}>{notes()[`yes:${other.id}`] || yesFailure(server()!, other)}</Text></View></If>
              </View>
            ))}
            {(server() ? notUsing(server()!) : []).map((other) => (
              <View>
                <Row
                  testID={`computer-not-using-${other.id}`}
                  title={`${other.name} can't use ${server()!.name}`}
                  trailing={<PillButton title="Allow" busy={busy() === `yes:${other.id}`} disabled={Boolean(busy())} onPress={() => void answer(other, server()!, other)} />}
                />
                <If when={notes()[`yes:${other.id}`] || yesFailure(server()!, other)}><View class="px-4 pb-3"><Text class="text-sub text-muted-foreground" android={{ accessibilityLiveRegion: "polite" }}>{notes()[`yes:${other.id}`] || yesFailure(server()!, other)}</Text></View></If>
              </View>
            ))}
            <If when={notes()["agent-use"]}><View class="px-4 pb-3"><Text class="text-sub text-destructive" android={{ accessibilityLiveRegion: "polite" }}>{notes()["agent-use"]}</Text></View></If>
          </Section>

          <If when={reachable() && update()?.version}><Section>
              <Row title="Mewla" value={`Version ${update()!.version}`} accessibilityLabel={`Mewla on this computer, Version ${update()!.version}`} />
            </Section></If>

          <If when={rules() !== null}><Section title="Rules" footer={notes().rules || undefined}>
              <Field testID="computer-rules" accessibilityLabel="Rules for agents on this computer" multiline value={rulesTyped()} placeholder="Ask before using the screen while I'm in a call."
                onChange={(v) => rulesTyped.set(v)} onCommit={() => void saveRules()} />
            </Section></If>

          <Section title="Name">
            <Field testID="computer-name" accessibilityLabel="Computer name" value={name()} onChange={(v) => name.set(v)} onCommit={() => void saveName()} />
          </Section>
          <If when={server()!.transportKind !== "link"} else={<Section title="Address">
              <Row testID="computer-link" title="Mewla Relay" value={isCurrent() && connection() === "connected" ? linkPathText(transportPath()) : "Not connected"} />
            </Section>}><Section title="Address" footer={notes().address || undefined}>
              <Field testID="computer-address" accessibilityLabel="Address" mono keyboardType="url" value={address()} placeholder="https://mewla.example.com" onChange={(v) => address.set(v)} onCommit={() => void saveAddress()} />
            </Section></If>

          <If when={!isCurrent()}><Section>
              <Row
                testID="computer-use"
                lead={tile("swap-horizontal")}
                title="Use this computer"
                disabled={Boolean(busy())}
                onPress={() => {
                  void setServerAutoConnect(props.id, true);
                  switchTo(server());
                }}
              />
            </Section></If>
          {/* This Mac is Mewla for Mac's own computer: never removed (owner 11-23). */}
          <If when={!isThisMac(server())}><Section>
            <Row
              testID="computer-remove"
              destructive
              icon="trash"
              title="Remove computer"
              disabled={Boolean(busy())}
              trailing={<If when={busy() === "remove"}><Spinner size={16} /></If>}
              onPress={() => void remove()}
            />
          </Section></If>
        </View>}><EmptyState title="This computer is no longer paired" /></If>
    </Page>
  );
}
