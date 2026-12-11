/** From the Expo app's services/workerPresentation.ts. */
import type { Worker } from './workers';
import { displayPathSubtitle, pathBasename } from '../timeline/pathDisplay';
import {
  detectTerminalFlavor,
  terminalFlavorLabel,
  type TerminalFlavor,
} from './terminalFlavor';

export type AgentKind = 'terminal' | 'claude' | 'codex' | 'grok' | 'pi' | 'opencode' | 'dsh' | 'antigravity';
export type WorkerTitleSource = 'alias' | 'explicit_name' | 'default';
export type { TerminalFlavor };

export type PresentedWorker = {
  kind: AgentKind;
  terminalFlavor: TerminalFlavor;
  title: string;
  shortTitle: string;
  subtitle: string;
  typeLabel: string;
  cwdBase: string;
  titleSource: WorkerTitleSource;
};

export function presentWorker(agent: Pick<Worker, 'name' | 'project' | 'cwd' | 'command' | 'provider' | 'summary' | 'last_output_lines'> & Partial<Pick<Worker, 'computer' | 'lent_to'>>, alias?: string): PresentedWorker {
  const kind = agentKindFromProvider(agent.provider);
  const terminalFlavor =
    kind === 'terminal' ? detectTerminalFlavor(agent) : 'shell';
  const label = [typeLabel(kind, terminalFlavor), workerComputerLabel(agent)].filter(Boolean).join(' · ');
  const cwd = normalize(agent.cwd);
  const cwdBase = pathBasename(cwd);
  const project = normalize(agent.project);
  const cleanName = sanitizeName(agent.name);
  const explicitAlias = normalize(alias);
  const location = project || cwdBase;
  const fallbackTitle = location || defaultTitle(kind);

  if (explicitAlias) {
    return {
      kind,
      terminalFlavor,
      title: explicitAlias,
      shortTitle: explicitAlias,
      subtitle: buildSubtitle(label, cwd || project),
      typeLabel: label,
      cwdBase,
      titleSource: 'alias',
    };
  }

  const hasWorkerTitle = cleanName && !isGenericWorkerTitle(cleanName, kind);
  const title = hasWorkerTitle ? cleanName : fallbackTitle;

  return {
    kind,
    terminalFlavor,
    title,
    shortTitle: hasWorkerTitle ? title : (location || shortDefaultTitle(kind)),
    subtitle: buildSubtitle(label, location || cwd),
    typeLabel: label,
    cwdBase,
    titleSource: hasWorkerTitle ? 'explicit_name' : 'default',
  };
}

const AGENT_KINDS: ReadonlySet<string> = new Set<AgentKind>(['claude', 'codex', 'grok', 'pi', 'opencode', 'dsh', 'antigravity']);

/**
 * The kind to present a Worker as. The daemon names the provider of the
 * Worker's executor; a Worker with none (a plain terminal, or a provider this
 * app has no art for) is a terminal. The command line is never read.
 */
export function agentKindFromProvider(provider?: string): AgentKind {
  return provider && AGENT_KINDS.has(provider) ? (provider as AgentKind) : 'terminal';
}

function isGenericWorkerTitle(name: string, kind: AgentKind): boolean {
  if (!name) return true;
  const lower = name.toLowerCase().replace(/\s+/g, ' ').trim();
  if (
    kind === 'claude' && (
      lower === 'claude' ||
      lower === 'claude code' ||
      lower === 'claude-code'
    )
  ) return true;
  if (kind === 'codex' && (lower === 'codex' || lower === 'openai codex')) return true;
  if (kind === 'grok' && (lower === 'grok' || lower === 'grok cli' || lower === 'xai grok')) return true;
  if (kind === 'antigravity' && (lower === 'agy' || lower === 'antigravity' || lower === 'antigravity cli')) return true;
  if (kind === 'pi' && (lower === 'pi' || lower === 'pi coding agent')) return true;
  if (kind === 'opencode' && (lower === 'opencode' || lower === 'open code')) return true;
  return (
    lower === 'zsh' ||
    lower === 'bash' ||
    lower === 'sh' ||
    lower === 'fish' ||
    lower === 'shell' ||
    lower === 'terminal' ||
    lower === 'node' ||
    lower === 'bun' ||
    lower === 'python' ||
    lower === 'python3' ||
    lower.startsWith('./') ||
    lower.startsWith('/')
  );
}

function sanitizeName(value?: string): string {
  const trimmed = normalize(value);
  if (!trimmed) return '';
  return trimmed.replace(/\s+\([^)]+\)\s*$/, '').trim();
}

function normalize(value?: string): string {
  return value?.trim() || '';
}

function defaultTitle(kind: AgentKind): string {
  switch (kind) {
    case 'claude':
      return 'Claude';
    case 'codex':
      return 'Codex';
    case 'grok':
      return 'Grok';
    case 'pi':
      return 'Pi';
    case 'dsh': return 'DSH';
    case 'antigravity': return 'Antigravity';
    case 'opencode':
      return 'OpenCode';
    default:
      return 'Shell';
  }
}

function shortDefaultTitle(kind: AgentKind): string {
  switch (kind) {
    case 'claude':
      return 'Claude';
    case 'codex':
      return 'Codex';
    case 'grok':
      return 'Grok';
    case 'pi':
      return 'Pi';
    case 'dsh': return 'DSH';
    case 'antigravity': return 'Antigravity';
    case 'opencode':
      return 'OpenCode';
    default:
      return 'Shell';
  }
}

/** "Claude Code", "OpenAI Codex", a terminal's flavor: the agent a Session runs, by name. */
export function typeLabel(kind: AgentKind, terminalFlavor: TerminalFlavor): string {
  switch (kind) {
    case 'claude':
      return 'Claude Code';
    case 'codex':
      return 'OpenAI Codex';
    case 'grok':
      return 'Grok';
    case 'pi':
      return 'Pi';
    case 'dsh': return 'DSH';
    case 'antigravity': return 'Antigravity';
    case 'opencode':
      return 'OpenCode';
    default:
      return terminalFlavorLabel(terminalFlavor);
  }
}

function buildSubtitle(label: string, location: string): string {
  const compactLocation = displayPathSubtitle(location);
  return [label, compactLocation].filter(Boolean).join(' · ');
}

/** Where a Worker runs, when that is not simply here: "on Mac" for this computer's Worker on another one, "for Mac's Brain" for another Brain's Worker running here. */
export function workerComputerLabel(agent: Partial<Pick<Worker, 'computer' | 'lent_to'>>): string {
  if (agent.computer) return `on ${agent.computer}`;
  if (agent.lent_to) return `for ${agent.lent_to}'s Brain`;
  return '';
}

/** The other computer a Worker runs on, for the computer mark on its Work's card and rows; none for a local one. */
export interface WorkerWhere {
  name: string;
  /** That computer's pinned id (its page opens by it). */
  daemonId?: string;
  /** It is not heard from now: the Worker keeps running there, but nothing comes back until it is. */
  away: boolean;
}

export function workerWhere(agent: Partial<Pick<Worker, 'computer' | 'computer_id' | 'computer_quiet_since'>> | undefined): WorkerWhere | undefined {
  const name = agent?.computer?.trim();
  if (!name) return undefined;
  return { name, daemonId: agent?.computer_id?.toLowerCase() || undefined, away: Boolean(agent?.computer_quiet_since) };
}
