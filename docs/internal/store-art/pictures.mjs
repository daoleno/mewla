// What the store pictures say and show, in order: the landing page's own headlines (site/index.html) and felt cats
// (site/landing), each over one capture of the app. `cats` place a sticker in hundredths of the picture's width, from its
// bottom edge; a set scales them (render.mjs, SETS), and `phone` or `tablet` places one differently there (null leaves it out). Neither store's set may name the other's platform.
const felt = (name) => `site/landing/felt/${name}.webp`;
const PLANE = "site/landing/flight.webp";

export const PICTURES = [
  { name: "night", capture: "morning", head: ["Naps all day.", "Ships all night."], line: "Run your AI agents from your phone.", h: 13.4,
    cats: [{ src: PLANE, width: 62, right: -2, bottom: 5, phone: { width: 48, right: 0, bottom: 1 }, tablet: { width: 38, right: -2 } }] },
  { name: "agents", capture: "goal", head: ["One goal.", "Many agents."], line: "Brain splits the work and checks results.", h: 15.4, cream: true,
    cats: [{ src: felt("helper-check"), width: 34, left: 2, bottom: 2 }, { src: felt("helper-read"), width: 32, left: 67, bottom: 2, tablet: null }, { src: felt("brain"), width: 43, left: 28, bottom: 2, tablet: { left: undefined, right: 0, width: 38 } }] },
  { name: "ask", capture: "ask", head: ["Only when", "Brain needs you."], line: "Answer with one tap.", h: 12.9,
    cats: [{ src: felt("call"), width: 45, right: 0, bottom: -8 }] },
  { name: "everyday", capture: "venues", head: ["More than", "code."], line: "Get research, plans and invites done.", h: 15.4, cream: true,
    cats: [{ src: felt("ex-research"), width: 56, right: 0, bottom: 1, tablet: { width: 37, right: -1 } }] },
  { name: "schedule", capture: "calendar", head: ["On time.", "Or when", "things change."], h: 12.4, dark: true,
    cats: [{ src: felt("moon"), width: 44, right: 1, bottom: 2 }] },
  { name: "computers", capture: "computers", head: ["Your computers.", "Your tools."], line: "Agents work on your own machines.", h: 12, cream: true,
    cats: [{ src: felt("switch"), width: 46, right: 0, bottom: 0 }] },
  { name: "takeover", capture: "session", head: ["Take over", "from your phone."], line: "Read, reply, approve.", h: 11.8, tablet: false,
    cats: [{ src: felt("takeover"), width: 31, left: 5, bottom: -4, phone: { bottom: -7 } }] },
];

export const FEATURE = { head: ["Naps all day.", "Ships all night."], line: "Tell Brain the goal. It leads a team of agents.", cat: PLANE };
