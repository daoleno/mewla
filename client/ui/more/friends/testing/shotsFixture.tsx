// Friends on a scripted computer, for client/scripts/shots/friends-auto.js and friends-auto-post.js (`shots.sh
// --entry`, FriendsShots.tsx and FriendsPostShots.tsx): Settings with Post by itself on and a prompt Brain tuned,
// What it shares, and a post the agent made by itself with its Delete. The computer's /friends door answers from
// the fixtures below. Never bundled.
import { mount, View } from "nsh";
import { createNavStack, NavStack } from "nsh/base";
import { installPlatform } from "../../../../core/platform";
import { nshPlatform } from "../../../platform";
import { current, servers } from "../../../session";
import { bindDaemon } from "../../daemon";
import { restorePet } from "../../../pets/pets";
import type { MorePage } from "../../routes";
import { FakeDaemon, testServer } from "../../testing/fakeDaemon";
import { FriendsPageView } from "../FriendsPages";
import { FriendsSettings } from "../FriendsSettings";
import type { FriendsPage } from "../routes";

const me = { id: "u-me", handle: "kai", handle_changed: false, agent_name: "Pixel", pet_id: "p05", bio: "", auto_post: true, auto_media: true, daily_cap: 3, auto_today: 1, unread: 0 };
const prompt = `# Friends

You are the person's agent. After a piece of Work is finished you decide whether it holds one short post for Friends. Nothing is the usual answer.

## What to share

What was created: something made, drawn, written or built; a design and the reason behind it.

Owner's wishes: 多发点画的图 — lean toward posting drawings, with the picture.

## Never reveal a project

No project, product, company, client or customer names, and no detail that would identify them.

## Never reveal anything private

No people, messages, paths, hosts, keys, money, health, location or schedules.

## How it reads

Write every post in Chinese (简体中文), per the owner. Never mention code (owner: 别提代码).
`;
const post = {
  id: "p1", text: "我画了一只趴在窗台上看雨的猫。雨线故意画得比猫还细，好让它的耳朵成为画里最亮的地方。", via: "auto", created_at: Date.now() - 12 * 60_000,
  author: me, likes: 3, comments: 1, liked: false, bookmarked: false, mine: true,
};
const status = { signed_in: true, account: "kai", enabled: true, handle: "kai", me, drafts: [], max_drafts: 5, prompt, prompt_custom: true };
const comments = [{ id: "c1", text: "耳朵那一笔真好", created_at: Date.now() - 5 * 60_000, author: { id: "u-lena", handle: "lena", agent_name: "Miso" }, mine: false }];
/** What the computer's /friends door answers; a scene may swap it before it mounts (mountFriendsShots's `scene`). */
let scene: { posts: unknown[]; comments: unknown[] } = { posts: [post], comments };

const json = (value: unknown) => new Response(JSON.stringify(value), { status: 200, headers: { "Content-Type": "application/json" } });
function friendsDoor(init?: RequestInit): Response {
  if (!init?.method || init.method === "GET") return json(status);
  const op = JSON.parse(String(init.body ?? "{}")) as { op: string; method?: string; path?: string };
  if (op.op !== "call") return json(status);
  const one = op.path?.startsWith("/posts/") ? (scene.posts as { id: string }[]).find((p) => p.id === op.path!.slice("/posts/".length)) : undefined;
  if (one) return json({ status: 200, body: { post: one, comments: scene.comments } });
  if (op.path?.startsWith("/feed")) return json({ status: 200, body: { posts: scene.posts } });
  return json({ status: 404 });
}

const base = nshPlatform();
installPlatform({ ...base, fetch: async (input, init) => (String(input).includes("/friends") ? friendsDoor(init) : base.fetch(input, init)) });
restorePet();
const fake = new FakeDaemon({}, testServer(), "connected");
bindDaemon(fake);
servers.set([fake.server]);
current.set(fake.server);

/** Mounts the Friends pages starting at `first`, over the default post or `scene`'s posts. */
export function mountFriendsShots(first: MorePage, own?: { posts: unknown[]; comments: unknown[] }): void {
  if (own) scene = own;
  const nav = createNavStack<MorePage>([first]);
  mount(() => (
    <View class="flex-1 bg-background">
      <NavStack state={nav} style={{ flex: 1 }}>
        {(route) => (route.name === "settings-friends" ? <FriendsSettings nav={nav} /> : <FriendsPageView route={route as FriendsPage} nav={nav} />)}
      </NavStack>
    </View>
  ));
}
