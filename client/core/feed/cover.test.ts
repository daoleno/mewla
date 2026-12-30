import { describe, expect, test } from "bun:test";
import { COVER, coverOf, DESIGNS, designOf, ems, fitCover, lineHeight, type Design } from "./cover";
import type { FeedCard, FeedCover } from "./feed";

const old = (headline: string) => coverOf({ id: headline, headline, cover: null } as FeedCard);
const written = (more: Partial<FeedCover> = {}): FeedCover => ({ lines: ["The kettle", "that waits", "at 80°"], stress: "80°", emoji: "🫖", subject: "life", ...more });

describe("a cover of words", () => {
  test("what the round wrote stands as it wrote it", () => {
    const cover = written();
    expect(coverOf({ headline: "Else", cover } as FeedCard)).toBe(cover);
  });

  test("a card from before gets its hook out of its headline: a clause to a line, no word or title torn, the number or the title stressed", () => {
    expect(old("《山中钟声》：新年音乐会")).toEqual({ lines: ["《山中钟声》", "新年音乐会"], stress: "《山中钟声》", emoji: "🎵", subject: "stage" });
    expect(old("指数全年上涨12%，三涨四跌").stress).toBe("12%");
    expect(old("Kettle 4 rests at any degree you set").lines.join(" ")).toBe("Kettle 4 rests at any degree you set");
    expect(old("Kettle 4 rests at any degree you set").stress).toBe("");
    expect(old("The lake ferry keeps its winter hours until March, and the morning boat is back").lines.length).toBeLessThanOrEqual(4);
    expect(old("版本1.5.0 发布").lines.join("")).toContain("1.5.0");
    expect(old("！？").lines.length).toBeGreaterThan(0);
  });

  test("nothing of a headline too long for a hook is cut: its clause stands there whole", () => {
    for (const headline of ["市场预计山中茶馆2027年1月再加价25个铜板的概率为85%", "The lake ferry keeps its winter hours until March for all who cross with a bicycle or a dog", "长".repeat(60)]) {
      const { lines } = old(headline);
      expect(lines.join("").replace(/\s/g, "")).toBe(headline.replace(/\s/g, ""));
      expect(lines.length).toBeLessThanOrEqual(6);
      expect(lines.join("")).not.toContain("…");
    }
  });

  test("any words of any length stay inside the cover, at any width", () => {
    const covers = [
      written(), written({ lines: ["茶壶"], stress: "", emoji: "" }), written({ lines: ["能在八十度停一小时的那个水壶"], stress: "八十度" }),
      written({ lines: ["Donaudampfschifffahrt", "WWWWWWWWWWWWWW", "a", "MMMM 88%"], stress: "88%" }), old("Donaudampfschifffahrtsgesellschaftskapitän"), old("埃及亚历山大西部墓地发掘出托勒密与罗马时期的彩绘陶棺与随葬品，全部展出"),
    ];
    for (const width of [138, 187, 240, 420]) {
      for (const design of DESIGNS) {
        for (const cover of covers) {
          const fit = fitCover(cover, design, width);
          for (const line of fit.lines) expect(line.size === COVER.small || ems(line.before + line.stress + line.after) * line.size <= width - 2 * COVER.pad).toBe(true);
          expect(fit.lines.reduce((sum, line) => sum + lineHeight(line), 2 * COVER.pad)).toBeLessThanOrEqual(fit.height);
        }
      }
    }
  });

  test("a large word stands alone, and the comma after it goes", () => {
    const fit = fitCover(written({ lines: ["No cuts,", "ninety minutes"], stress: "No cuts" }), "number", 187);
    expect(fit.lines.map((line) => line.stress || line.before)).toEqual(["No cuts", "ninety minutes"]);
    expect(fit.lines[0]!.size).toBeGreaterThan(fit.lines[1]!.size * 1.5);
  });

  test("a subject has its designs, never one of the last two; the large number only for few words", () => {
    expect(designOf(written(), [])).toBe("tint");
    expect(designOf(written({ subject: "money", stress: "12%" }), [])).toBe("number");
    expect(designOf(written({ subject: "money", stress: "a long stretch of it" }), [])).toBe("tint");
    let before: Design[] = [];
    for (let i = 0; i < 12; i += 1) {
      const next = designOf(written({ subject: "unknown", stress: "" }), before);
      expect(before.slice(-2)).not.toContain(next);
      before = [...before, next];
    }
  });
});
