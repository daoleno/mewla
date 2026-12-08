import type { AgentExtensionsScope } from "../../../core/extensions/agentExtensionsModel";

/** Extensions: the services Brain may use, and what each agent installed itself. */
export type ExtensionsPage =
  | { name: "extensions" }
  | { name: "extensions-service"; id: string }
  | { name: "extensions-tools"; service: string; account?: string }
  /** `project`: the folder whose Skills and Plugins are listed beside the global ones (a Session's). */
  | { name: "extensions-agent"; scope: AgentExtensionsScope; project?: string };
