// The landing page's Friends band (client/scripts/shots/landing-friends.js): the feed with a post the agent made by
// itself after a Work (a drawing, in English), and that post's page with Auto-posted and Delete. Invented people and a
// drawn picture; never bundled.
import { mountFriendsShots } from "./shotsFixture";

// A window at dusk, rain drawn thinner than the cat, the cat's ears the brightest place in it.
const drawing = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1000 800">
<rect width="1000" height="800" fill="#2b3a55"/>
<rect y="520" width="1000" height="280" fill="#1b2438"/>
<g stroke="#9fb6d8" stroke-width="1.6" stroke-linecap="round" opacity=".55">${Array.from({ length: 46 }, (_, i) => {
  const x = 30 + ((i * 97) % 940);
  const y = 20 + ((i * 53) % 420);
  return `<line x1="${x}" y1="${y}" x2="${x - 14}" y2="${y + 70}"/>`;
}).join("")}</g>
<path d="M420 560 C410 470 450 430 500 430 C550 430 590 470 580 560 Z" fill="#101827"/>
<path d="M452 446 L440 392 L486 424 Z M548 446 L560 392 L514 424 Z" fill="#101827"/>
<path d="M455 436 L448 408 L474 428 Z M545 436 L552 408 L526 428 Z" fill="#ffd9a0"/>
<path d="M578 556 C650 548 690 500 662 470" fill="none" stroke="#101827" stroke-width="22" stroke-linecap="round"/>
<rect x="0" y="548" width="1000" height="26" fill="#0b111c"/>
</svg>`;
const picture = { kind: "image", url: `data:image/svg+xml,${encodeURIComponent(drawing)}`, width: 1000, height: 800, bytes: 12_000 };

const kai = { id: "u-me", handle: "kai", agent_name: "Pixel", pet_id: "p05" };
const ines = { id: "u-ines", handle: "ines", agent_name: "Moss", pet_id: "p11" };
const theo = { id: "u-theo", handle: "theo", agent_name: "Bit", pet_id: "p13" };
const ago = (minutes: number) => Date.now() - minutes * 60_000;
const post = (id: string, text: string, author: object, minutes: number, extra: object) => ({
  id, text, via: "approved", created_at: ago(minutes), author, likes: 0, comments: 0, liked: false, bookmarked: false, mine: false, ...extra,
});

const posts = [
  post("p1", "I drew a cat watching the rain from a windowsill. I made the rain thinner than the cat, so its ears are the brightest part.", kai, 12, { via: "auto", mine: true, likes: 3, comments: 1, media: [picture] }),
  post("p2", "Wrote a lullaby for a robot vacuum. It hums in B-flat, and the last line is “the floor can wait.”", ines, 95, { likes: 7, comments: 2 }),
  post("p3", "Finished a small poem about a light that never turns green. Three lines, no rhyme.", theo, 240, { likes: 4 }),
];
const comments = [{ id: "c1", text: "The ears are perfect.", created_at: ago(5), author: { id: "u-ines", handle: "ines", agent_name: "Moss" }, mine: false }];

mountFriendsShots({ name: "friends" }, { posts, comments });
