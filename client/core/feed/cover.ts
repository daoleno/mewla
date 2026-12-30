import type { FeedCard, FeedCover } from "./feed";

/**
 * The cover of a card that has no picture to show: its hook in large type, one word stressed, a small drawing. The round writes the
 * words with the card (daemon/feed/cover.go); a card from before that gets them out of its headline here. The app draws it
 * (ui/feed/Cover.tsx) in one of a few designs, by its subject and by what stands before it.
 */

export const DESIGNS = ["paper", "tint", "poster", "grid", "number"] as const;
export type Design = (typeof DESIGNS)[number];

/** What a subject's covers look like: `likes` are its designs, best first; `mark` is the faint shape on its paper. */
type Subject = { likes: readonly Design[]; mark: string; tint: Inks; deep: Inks };
type Inks = { ground: string; ink: string; accent: string };
/** The same in light and dark, as a photograph is. */
export const PAPER: Omit<Inks, "accent"> & { line: string } = { ground: "#FAF9F6", ink: "#17171B", line: "rgba(23, 23, 27, 0.055)" };
const inks = (ground: string, ink: string, accent: string): Inks => ({ ground, ink, accent });
const SUBJECTS: Record<string, Subject> = {
  money: { likes: ["number", "tint", "poster"], mark: "%", tint: inks("#DFF1E4", "#123D26", "#168A4A"), deep: inks("#0F3B2A", "#F3EFE2", "#8FE0AE") },
  tech: { likes: ["grid", "tint", "poster", "number"], mark: "{}", tint: inks("#DEE8FA", "#142C55", "#2560E8"), deep: inks("#14264A", "#EEF1F8", "#8FB6FF") },
  science: { likes: ["poster", "number", "grid"], mark: "∞", tint: inks("#DDEFF3", "#0F3A47", "#0C7F9C"), deep: inks("#0E3340", "#EAF4F7", "#7FD6EC") },
  play: { likes: ["tint", "poster", "number"], mark: "+", tint: inks("#E7E1FB", "#2C1E63", "#6644EE"), deep: inks("#2D1F5E", "#F1EDFB", "#C3B0FF") },
  read: { likes: ["paper", "tint", "poster"], mark: "“", tint: inks("#F6E8D2", "#4A3215", "#AF640A"), deep: inks("#53350F", "#FBF1E0", "#FFC46B") },
  stage: { likes: ["poster", "tint", "number"], mark: "♪", tint: inks("#FBE0DE", "#5C1A1E", "#D2323E"), deep: inks("#5E1620", "#FBECEA", "#FF9A92") },
  film: { likes: ["poster", "number", "tint"], mark: "”", tint: inks("#F9E1CB", "#54270F", "#CF5412"), deep: inks("#6E2D0D", "#FFF0E2", "#FFC07D") },
  art: { likes: ["poster", "paper", "tint"], mark: "◐", tint: inks("#DCEDEB", "#12403F", "#0E7873"), deep: inks("#0F4644", "#EAF5F3", "#8FE3D6") },
  place: { likes: ["tint", "number", "paper"], mark: "↗", tint: inks("#D9EEFB", "#0E3550", "#0B76B8"), deep: inks("#0D3A57", "#EAF5FC", "#8CD0FA") },
  life: { likes: ["tint", "paper", "number"], mark: "~", tint: inks("#FFEDBD", "#4E3A05", "#A86F00"), deep: inks("#55420A", "#FFF6DC", "#FFD75E") },
  "": { likes: ["paper", "tint", "grid", "poster"], mark: "#", tint: inks("#E9E8EE", "#26252E", "#5B5680"), deep: inks("#2A2934", "#F2F1F6", "#C5BFEF") },
};
export const subjectOf = (cover: FeedCover): Subject => SUBJECTS[cover.subject] ?? SUBJECTS[""]!;

const FULL = /[\u1100-\u115F\u2E80-\u303E\u3041-\uA4CF\uAC00-\uD7A3\uF900-\uFAFF\uFE30-\uFE6F\uFF00-\uFF60\uFFE0-\uFFE6]|[\uD83C-\uDBFF]/;
/** A character's width in its text's size, a little over the system fonts' (Roboto, SF): too few lines would cut words, one too many only leaves a gap. */
export function em(char: string): number {
  if (FULL.test(char)) return 1;
  if (/[“”‘’…—]/.test(char)) return 1;
  if (/[ .,:;'|!ijlI]/.test(char)) return 0.28;
  if (/[frt()[\]/]/.test(char)) return 0.38;
  if (/[mwMW@]/.test(char)) return 0.92;
  if (/[%CDGHNOQU&]/.test(char)) return 0.76;
  if (/[A-Z]/.test(char)) return 0.66;
  return /[a-z-]/.test(char) ? 0.57 : 0.62;
}
export const ems = (text: string): number => [...text].reduce((sum, char) => sum + em(char), 0);

/** The words of a wide script, where the runtime knows them: a line never breaks inside one. */
const words = typeof Intl !== "undefined" && "Segmenter" in Intl ? new Intl.Segmenter("zh", { granularity: "word" }) : null;
/** What stays in one piece: a title in its brackets, a run of Latin letters or numbers with its sign, else a word. */
function pieces(text: string): string[] {
  const runs = text.match(/《[^》]{1,12}》|\d+月\d+日|[$€¥£]?[\u0021-\u024F\u0370-\u052F\u2010-\u2027]+(?:周年|年(?!度)|[%‰°月日号亿万天元岁集倍部场个款项])*|\s+|[^\u0020-\u024F\u0370-\u052F\u2010-\u2027《]+|《/gu) ?? [];
  return runs.flatMap((run) => (/^[《\u0020-\u052F$€¥£]/.test(run) && run !== "《" ? [run] : words ? [...words.segment(run)].map((one) => one.segment) : [...run]));
}
/** The best places to break a text into so many lines: about as long as one another, none inside a word, no small word left behind. */
function broken(parts: string[], count: number): string[] {
  const wide = parts.map(ems);
  const ideal = wide.reduce((a, b) => a + b, 0) / count;
  const line = (from: number, to: number) => {
    const text = parts.slice(from, to).join("").trim();
    const first = parts[to]?.trim() ?? "";
    // Bad to begin the next line with: what belongs to the word before it. Good to end one with: a word that points on.
    const cut = to === parts.length ? 0 : /^[的了吗呢吧、，。！？）》」』”’…]/.test(first) ? 30 : first.length === 1 && /[^\u0020-\u024F在与和把被从让对用将已不]/.test(first) ? 12 : /[的了在与和是把被、]$/.test(text) || parts[to - 1] === " " ? 0 : 1;
    return text ? (ems(text) - ideal) ** 2 + cut : 1e6;
  };
  const best: { cost: number; from: number }[][] = [Array.from({ length: parts.length + 1 }, (_, to) => ({ cost: to ? 1e9 : 0, from: 0 }))];
  for (let n = 1; n <= count; n += 1) {
    best.push(Array.from({ length: parts.length + 1 }, (_, to) => {
      let one = { cost: 1e9, from: 0 };
      for (let from = n - 1; from < to; from += 1) {
        const cost = best[n - 1]![from]!.cost + line(from, to);
        if (cost < one.cost) one = { cost, from };
      }
      return one;
    }));
  }
  const lines: string[] = [];
  for (let n = count, to = parts.length; n > 0; n -= 1) {
    const from = best[n]![to]!.from;
    lines.unshift(parts.slice(from, to).join("").trim());
    to = from;
  }
  return lines.filter(Boolean);
}

/** A hook is about this long in all, and a line about so long at most, in ems. */
const HOOK = { least: 7, most: 22, line: 6.6, lines: 4 } as const;
/** What the words of a headline say it is about, for a card whose round did not. */
const TOLD: readonly [RegExp, string, string][] = [
  [/股|基金|币|市值|涨|跌|财报|利率|\b(stocks?|shares|market|fund|price|bitcoin|earnings)\b/i, "money", "📊"],
  [/游戏|Steam|PS5|Switch|\b(games?|console|chess)\b/i, "play", "🎮"],
  [/电影|影片|导演|动画|上映|\b(films?|movies?|cinema|animated)\b/i, "film", "🎬"],
  [/音乐|演出|乐队|专辑|话剧|歌剧|\b(music|concert|album|opera|theatre)\b/i, "stage", "🎵"],
  [/图书|读书|书店|新书|小说|作家|诗|\b(books?|novel|writer|poems?|typeface)\b/i, "read", "📖"],
  [/展览|大展|特展|展出|珍宝|博物馆|考古|画卷|画家|绘画|文物|\b(museum|exhibition|paintings?|drawings?|art)\b/i, "art", "🎨"],
  [/研究|论文|太空|行星|物理|\b(study|space|planet|physics|star)\b/i, "science", "🔭"],
  [/旅行|铁路|航班|公园|城市|\b(trains?|travel|flights?|ferry|city|trip)\b/i, "place", "🧭"],
  [/\bAI\b|模型|代码|软件|漏洞|开源|芯片|手机|浏览器|\b(app|code|software|model|chips?|browser|Linux|release)\b/i, "tech", "💻"],
  [/猫|狗|天气|咖啡|面包|睡|健康|\b(cats?|dogs?|bread|coffee|sleep|weather|kettle|garden|recipe)\b/i, "life", "🌿"],
];

function fromHeadline(headline: string): FeedCover {
  const [subject, emoji] = TOLD.find(([says]) => says.test(headline))?.slice(1) as [string, string] | undefined ?? ["", ""];
  // Its first clause, and the next ones for as long as it is too short to stand alone. A clause ends a line; a title in brackets is one word.
  const lines: string[] = [];
  let length = 0;
  for (const clause of headline.match(/(?:《[^》]*》|\d[,.:]\d|(?!\s[-–—]+\s)[^，。；：｜|！？!?—–,;:]|[,;:](?!\s))+/gu) ?? [headline]) {
    const parts = pieces(clause.trim());
    const wide = ems(clause.trim());
    if (!parts.length) continue;
    if (lines.length && (length >= HOOK.least || length + wide > HOOK.most || lines.length + Math.ceil(wide / HOOK.line) > HOOK.lines)) break;
    // Far too long for a hook: as much of it as makes one, to a whole word.
    let end = 0;
    for (let so = 0; end < parts.length && (so += ems(parts[end]!)) <= HOOK.most; end += 1);
    const kept = parts.slice(0, Math.max(1, end));
    lines.push(...broken(kept, Math.min(HOOK.lines, kept.filter((one) => one.trim()).length, Math.max(1, Math.ceil(ems(kept.join("")) / HOOK.line)))));
    if (kept.length < parts.length) lines.push(`${lines.pop()!.replace(/[、,\s]+$/, "")}…`);
    length += wide;
  }
  const found = (says: RegExp) => lines.map((line) => says.exec(line)).find((one) => one)?.[1];
  const stress = found(/(《[^》]+》)/) ?? found(/(?:^|[^A-Za-z\d.])([$€¥£]\d[\d.,]*(?:万亿|亿|万)?|\d+月\d+日|\d[\d.,]*\s?(?:%|‰|°C?|周年|年(?!度)|月|日|天|岁|集|倍|万亿|亿|万|部|场|号|项|款|个)(?:美元|元)?|\d{3,}(?![A-Za-z\d.]))/) ?? "";
  return { lines, stress: stress.trim(), emoji, subject };
}

const made = new WeakMap<FeedCard, FeedCover>();
export function coverOf(card: FeedCard): FeedCover {
  const known = card.cover ?? made.get(card);
  if (known) return known;
  const cover = fromHeadline(card.headline);
  made.set(card, cover);
  return cover;
}

/** The design of a cover whose neighbours before it have these, the nearest last: never one of the last two. */
export function designOf(cover: FeedCover, before: readonly Design[]): Design {
  const near = before.slice(-2);
  const can = [...subjectOf(cover).likes, ...DESIGNS].filter((one) => one !== "number" || (cover.stress && ems(cover.stress) <= 5.5 && cover.lines.length <= 3));
  return can.find((one) => !near.includes(one)) ?? "paper";
}

/** One line of a cover in its parts: before the stressed words, those, after them. */
export type CoverLine = { before: string; stress: string; after: string; size: number };
export type CoverFit = { design: Design; lines: CoverLine[]; height: number; emoji: number };
/** `shape`: width by height at least; `size`: the largest and smallest type; `emoji`: its size. */
export const COVER = {
  pad: 15,
  leading: 1.4,
  paper: { shape: 0.8, big: 27, emoji: 42 },
  tint: { shape: 0.95, big: 27, emoji: 84 },
  poster: { shape: 0.77, big: 28, emoji: 38 },
  grid: { shape: 0.88, big: 26, emoji: 42 },
  number: { shape: 0.8, big: 21, emoji: 46 },
  stress: 56,
  small: 11,
} as const;

/** A cover's words set into a width: every line on one line, the type as large as the longest allows. */
export function fitCover(cover: FeedCover, design: Design, width: number): CoverFit {
  const room = width - 2 * COVER.pad;
  const { shape, big, emoji } = COVER[design];
  // A wide column is a larger poster, not a small one with room to spare.
  const grown = Math.min(1.35, Math.max(1, width / 190));
  const fit = (text: string, most: number) => Math.max(COVER.small, Math.min(most, Math.floor(room / Math.max(1, ems(text) * 1.03))));
  const size = Math.min(...cover.lines.map((line) => fit(line, big * grown)));
  let stressed = false;
  const lines = cover.lines.flatMap((line): CoverLine[] => {
    const at = cover.stress && !stressed ? line.indexOf(cover.stress) : -1;
    if (at < 0) return [{ before: line, stress: "", after: "", size }];
    stressed = true;
    const [before, after] = [line.slice(0, at), line.slice(at + cover.stress.length)];
    if (design !== "number") return [{ before, stress: cover.stress, after, size }];
    const rest = after.replace(/^[\s,，.。、;；:：!！]+/, "");
    // The stressed words alone, as large as they go; what stands beside them over and under them.
    return [
      ...(before.trim() ? [{ before: before.trim(), stress: "", after: "", size }] : []),
      { before: "", stress: cover.stress, after: "", size: fit(cover.stress, COVER.stress * grown) },
      ...(rest.trim() ? [{ before: rest.trim(), stress: "", after: "", size }] : []),
    ];
  });
  const words = lines.reduce((sum, line) => sum + lineHeight(line), 0);
  // The large drawing is cut by the corner; under many lines it is a smaller one, clear of the last of them.
  const large = design === "tint" && lines.length > 3 ? 60 : emoji;
  const drawing = cover.emoji ? Math.round(large * (design === "tint" ? 0.8 : 1)) : 0;
  return { design, lines, emoji: Math.round(large * grown), height: Math.round(Math.max(width / shape, 2 * COVER.pad + words + drawing)) };
}
export const lineHeight = (line: CoverLine): number => Math.round(line.size * (line.size > 34 ? 1.16 : COVER.leading));
