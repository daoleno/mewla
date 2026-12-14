import { announce, untracked, View } from "nsh";
import { permissionTitle, type PermissionItem } from "../../core/permissions/items";
import { EmptyState, Page } from "../kit/kit";
import type { PageNav } from "../more/routes";
import { current, servers } from "../session";
import { ComputerPermissions } from "./ComputerPermissions";

/** What a done row is called when the page says so on its way back. */
export function doneWords(item: PermissionItem): string {
  if (item === "agents") return "Agents on";
  if (item === "see_screen") return "Screen allowed";
  if (item.startsWith("computer:")) return "Allowed";
  return `${permissionTitle(item)} allowed`;
}

/**
 * Settings › Permissions (route `settings-permissions`): one computer's, the one in use unless the route names another
 * (`id`). A jump names its row (`item`): once that row is done the page says so and goes back where the person came
 * from, unless they went on from here.
 */
export function PermissionsPage(props: { id?: string; item?: PermissionItem; nav: PageNav }) {
  const server = () => servers().find((s) => s.id === (props.id ?? current()?.id)) ?? null;
  const depth = untracked(() => props.nav.routes?.().length ?? 0);
  const done = (item: PermissionItem) => {
    announce(doneWords(item));
    setTimeout(() => {
      // Still this page on top: back where the jump came from.
      if ((props.nav.routes?.().length ?? depth) === depth) props.nav.pop();
    }, 600);
  };
  return (
    <Page display title="Permissions" eyebrow={server() ? `${server()!.name || "Computer"}${server()!.id === current()?.id ? " · in use" : ""}` : undefined} testID="permissions-page">
      <If when={server()} else={<EmptyState title="No computer" />}>
        {/* A new computer in use (the page that follows it) is a page anew: nothing of the last one stays. */}
        <Each of={server() ? [server()!] : []} key={(s) => s.id}>{(s) => <ComputerPermissions server={s()} item={props.item} nav={props.nav} onDone={done} />}</Each>
      </If>
      <View class="h-6" />
    </Page>
  );
}
