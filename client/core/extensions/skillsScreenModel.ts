import type {
  InstalledSkill,
  ManagedSkillAgent,
  PackageFile,
} from "./skillsManagement";
import { skillAgentLabel } from "./skillsManagement";

export const MANAGED_SKILL_AGENTS: readonly ManagedSkillAgent[] = [
  "codex",
  "claude-code",
  "grok",
  "opencode",
  "pi",
  "antigravity",
];

export type SkillStatusFilter = "all" | "enabled" | "disabled";

export interface SkillFilters {
  agents: ManagedSkillAgent[];
  status: SkillStatusFilter;
}

export interface LogicalSkill {
  key: string;
  name: string;
  description?: string;
  copies: InstalledSkill[];
  primaryCopy: InstalledSkill;
  agents: ManagedSkillAgent[];
  enabled: boolean;
}

export interface SkillTreeNode {
  name: string;
  path: string;
  kind: "directory" | "file";
  file?: PackageFile;
  children: SkillTreeNode[];
}

/** The project a Skills read is for, as the page shows it. */
export type SkillsProjectView =
  | { kind: "global" }
  | { kind: "project"; path: string; name: string }
  /** Asked for, but its folder is not on the computer: the global Skills are listed. */
  | { kind: "gone"; path: string; name: string };

/** A folder's last name ("/srv/app/" → "app", "C:\\work\\app" → "app"). */
export function projectFolderName(path: string): string {
  const parts = path.split(/[\\/]+/).filter(Boolean);
  return parts[parts.length - 1] ?? path;
}

/**
 * What the page names: Global with no project chosen; the project while it is
 * read and once the computer read it; gone when the computer answered without
 * it (it drops a folder it does not have).
 */
export function skillsProjectView(
  requested: string,
  inventory: { cwd?: string } | undefined,
): SkillsProjectView {
  const path = requested.trim();
  if (!path) return { kind: "global" };
  const name = projectFolderName(path);
  return inventory && !inventory.cwd ? { kind: "gone", path, name } : { kind: "project", path, name };
}

export interface SkillsProjectChoice {
  path: string;
  name: string;
}

/**
 * The projects the picker offers: the computer's (its Sessions' folders that
 * are there, newest first), and the chosen one first when it is not among
 * them (a folder gone since, or one a Session opened the page on).
 */
export function skillsProjectChoices(
  projects: readonly string[],
  requested: string,
): SkillsProjectChoice[] {
  const chosen = requested.trim();
  const paths = chosen && !projects.includes(chosen) ? [chosen, ...projects] : [...projects];
  return paths.map((path) => ({ path, name: projectFolderName(path) }));
}

/** Whether a Skill has a copy in the project read (it is listed under that project's name). */
export function skillIsFromProject(skill: { copies: readonly { scope: string }[] }): boolean {
  return skill.copies.some((copy) => copy.scope === "project");
}

const agentOrder = new Map(
  MANAGED_SKILL_AGENTS.map((agent, index) => [agent, index]),
);

/**
 * Inventory entries are physical copies. The product surface is logical:
 * one name with every daemon-reported copy retained. This projection never
 * chooses a runtime winner; providers have different duplicate-name rules.
 */
export function groupLogicalSkills(
  skills: readonly InstalledSkill[],
): LogicalSkill[] {
  const groups = new Map<string, InstalledSkill[]>();
  for (const skill of skills) {
    const key = skill.name.toLocaleLowerCase();
    groups.set(key, [...(groups.get(key) ?? []), skill]);
  }
  return [...groups.entries()]
    .map(([key, unsortedCopies]) => {
      const copies = [...unsortedCopies].sort(
        (a, b) =>
          a.rootPath.localeCompare(b.rootPath) || a.id.localeCompare(b.id),
      );
      const primaryCopy = copies[0]!;
      const agents = MANAGED_SKILL_AGENTS.filter((agent) =>
        copies.some((copy) => copy.agents.includes(agent)),
      );
      agents.sort(
        (a, b) => (agentOrder.get(a) ?? 99) - (agentOrder.get(b) ?? 99),
      );
      return {
        key,
        name: primaryCopy.name,
        description:
          primaryCopy.description ||
          copies.find((copy) => copy.description)?.description,
        copies,
        primaryCopy,
        agents,
        enabled: copies.some((copy) => copy.enabled),
      };
    })
    .sort((a, b) => a.name.localeCompare(b.name));
}

export function filterLogicalSkills(
  skills: readonly LogicalSkill[],
  query: string,
  filters: SkillFilters,
): LogicalSkill[] {
  const needle = query.trim().toLocaleLowerCase();
  return skills
    .filter((skill) => {
      if (filters.status === "enabled" && !skill.enabled) return false;
      if (filters.status === "disabled" && skill.enabled) return false;
      if (
        filters.agents.length > 0 &&
        !filters.agents.some((agent) => skill.agents.includes(agent))
      )
        return false;
      if (!needle) return true;
      return [
        skill.name,
        skill.description,
        ...skill.copies.flatMap((copy) => [copy.location, copy.rootPath]),
      ].some((value) => value?.toLocaleLowerCase().includes(needle));
    })
    .sort((a, b) => a.name.localeCompare(b.name));
}

export function skillCopyLocation(copy: InstalledSkill): {
  label: string;
  path: string;
} {
  const agents = copy.agents.map(skillAgentLabel).join(", ") || "Local copy";
  const parts = copy.rootPath.replace(/\\/g, "/").split("/").filter(Boolean);
  const path =
    parts.length > 3 ? `.../${parts.slice(-3).join("/")}` : parts.join("/");
  return { label: `${copy.location} · ${agents}`, path };
}

export function buildSkillFileTree(
  files: readonly PackageFile[],
): SkillTreeNode[] {
  const root: SkillTreeNode[] = [];
  for (const file of [...files].sort((a, b) => a.path.localeCompare(b.path))) {
    const parts = file.path.split("/").filter(Boolean);
    let level = root;
    let path = "";
    parts.forEach((part, index) => {
      path = path ? `${path}/${part}` : part;
      const isFile = index === parts.length - 1;
      let node = level.find((candidate) => candidate.name === part);
      if (!node) {
        node = {
          name: part,
          path,
          kind: isFile ? "file" : "directory",
          file: isFile ? file : undefined,
          children: [],
        };
        level.push(node);
      }
      level = node.children;
    });
  }
  const sort = (nodes: SkillTreeNode[]) => {
    nodes.sort((a, b) =>
      a.kind === b.kind
        ? a.name.localeCompare(b.name)
        : a.kind === "directory"
          ? -1
          : 1,
    );
    nodes.forEach((node) => sort(node.children));
  };
  sort(root);
  return root;
}

export function defaultSkillFile(
  files: readonly PackageFile[],
): string | undefined {
  return (
    files.find((file) => file.path === "SKILL.md")?.path ??
    files.find((file) => file.previewStatus !== "binary")?.path
  );
}

/**
 * A Markdown file's text without its leading YAML frontmatter (`---` … `---`). The Overview
 * already shows a Skill's name and description; as Markdown, the block's closing `---` turns
 * its lines into a setext heading. Anything else is left as it is.
 */
export function skillMarkdownBody(content: string): string {
  const match = /^---\r?\n[\s\S]*?\r?\n---[ \t]*(?:\r?\n|$)/.exec(content);
  return match ? content.slice(match[0].length).replace(/^(?:[ \t]*\r?\n)+/, "") : content;
}

export function skillRenderer(
  kind: PackageFile["kind"],
  content?: string,
): "markdown" | "json" | "text" | "binary" | "invalid-json" {
  if (kind === "binary") return "binary";
  if (kind === "markdown") return "markdown";
  if (kind === "json") {
    try {
      JSON.parse(content ?? "");
      return "json";
    } catch {
      return "invalid-json";
    }
  }
  return "text";
}
