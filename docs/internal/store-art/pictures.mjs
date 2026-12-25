const felt = (name) => `site/landing/felt/${name}.webp`;
export const PICTURES = [
  { name: "night", capture: "morning", head: ["Naps all day.", "Ships all night."], line: "Your AI agents, run from your phone.",
    a: { h: 13.4, cats: [{ src: "site/landing/flight.webp", at: { width: 66, right: -3, top: 172 } }] },
    b: { h: 12.9, cats: [{ src: felt("moon"), at: { width: 56, right: -1, top: 166 } }] } },
  { name: "agents", capture: "goal", head: ["One goal.", "Many agents."], line: "Brain divides the work and checks it.",
    a: { h: 15.4, ground: "cream", cats: [{ src: felt("helper-check"), at: { width: 34, left: 2, top: 182 } }, { src: felt("helper-read"), at: { width: 32, right: 1, top: 182 } }, { src: felt("brain"), at: { width: 43, left: 29, top: 172 } }] },
    b: { h: 14.2, ground: "red", cats: [{ src: felt("brain"), at: { width: 62, right: 2, top: 162 } }] } },
  { name: "ask", capture: "ask", head: ["Only when", "Brain needs you."], line: "Answer with one tap.",
    a: { h: 12.9, cats: [{ src: felt("call"), at: { width: 46, right: 0, top: 178 } }] },
    b: { h: 11.5, ground: "butter", cats: [{ src: felt("call"), at: { width: 56, right: 1, top: 168 } }] } },
];
