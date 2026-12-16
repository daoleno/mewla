// The icon set's grammar (client/DESIGN.md "Iconography"): every glyph inside the 24 grid with 0.75 to spare, numbers
// in two decimals without exponents, and the two copies (kit/glyphs.ts drawn on a Canvas, icons/glyphs.ts the source of
// the template SVGs) the same drawings.
import { describe, expect, test } from "nsh/test";
import { MEWLA_GLYPHS as KIT } from "./glyphs";
import { MEWLA_GLYPHS as ICONS } from "../icons/glyphs";

type Box = { minX: number; minY: number; maxX: number; maxY: number };

const TOKEN = /[MmLlHhVvQqAaZzCcSsTt]|-?\d*\.?\d+(?:e-?\d+)?/g;

/** The extent of an SVG path of M, L, H, V, C, S, Q, A and Z (absolute or relative): control points count, arcs by their extremes. */
function bounds(d: string): Box {
  const tokens = d.match(TOKEN) ?? [];
  const box: Box = { minX: Infinity, minY: Infinity, maxX: -Infinity, maxY: -Infinity };
  const add = (x: number, y: number) => {
    box.minX = Math.min(box.minX, x);
    box.maxX = Math.max(box.maxX, x);
    box.minY = Math.min(box.minY, y);
    box.maxY = Math.max(box.maxY, y);
  };
  let i = 0;
  let cmd = "";
  let x = 0;
  let y = 0;
  let sx = 0;
  let sy = 0;
  const num = () => Number(tokens[i++]);
  while (i < tokens.length) {
    if (/[A-Za-z]/.test(tokens[i]!)) cmd = tokens[i++]!;
    const rel = cmd === cmd.toLowerCase();
    const ox = rel ? x : 0;
    const oy = rel ? y : 0;
    switch (cmd.toUpperCase()) {
      case "M":
      case "L": {
        x = ox + num();
        y = oy + num();
        if (cmd.toUpperCase() === "M") [sx, sy] = [x, y];
        add(x, y);
        if (cmd === "M") cmd = "L";
        if (cmd === "m") cmd = "l";
        break;
      }
      case "H": x = ox + num(); add(x, y); break;
      case "V": y = oy + num(); add(x, y); break;
      case "C": {
        add(ox + num(), oy + num());
        add(ox + num(), oy + num());
        x = ox + num();
        y = oy + num();
        add(x, y);
        break;
      }
      case "S":
      case "Q": {
        add(ox + num(), oy + num());
        x = ox + num();
        y = oy + num();
        add(x, y);
        break;
      }
      case "A": {
        const rx = num();
        const ry = num();
        num();
        const large = num();
        const sweep = num();
        const ex = ox + num();
        const ey = oy + num();
        arcExtremes(x, y, rx, ry, large === 1, sweep === 1, ex, ey).forEach(([px, py]) => add(px, py));
        x = ex;
        y = ey;
        break;
      }
      case "Z": x = sx; y = sy; break;
      default: throw new Error(`unexpected command ${cmd} in ${d}`);
    }
  }
  return box;
}

/** A circular arc's end points and whichever of its circle's four extremes it passes (rotation unused in the set). */
function arcExtremes(x1: number, y1: number, rx: number, ry: number, large: boolean, sweep: boolean, x2: number, y2: number): [number, number][] {
  const out: [number, number][] = [[x2, y2]];
  if (rx !== ry || rx === 0) return [...out, [x1 + Math.sign(x2 - x1) * rx, y1], [x1, y1 + Math.sign(y2 - y1) * ry]];
  const dx = (x1 - x2) / 2;
  const dy = (y1 - y2) / 2;
  let r = rx;
  const lambda = (dx * dx + dy * dy) / (r * r);
  if (lambda > 1) r *= Math.sqrt(lambda);
  const sign = large === sweep ? -1 : 1;
  const coef = sign * Math.sqrt(Math.max(0, (r * r - dx * dx - dy * dy) / (dx * dx + dy * dy)));
  const cx = coef * dy + (x1 + x2) / 2;
  const cy = -coef * dx + (y1 + y2) / 2;
  const angle = (px: number, py: number) => Math.atan2(py - cy, px - cx);
  const a1 = angle(x1, y1);
  let a2 = angle(x2, y2);
  if (sweep && a2 < a1) a2 += 2 * Math.PI;
  if (!sweep && a2 > a1) a2 -= 2 * Math.PI;
  for (const k of [-2, -1, 0, 1, 2, 3, 4].map((n) => (n * Math.PI) / 2)) {
    if ((sweep && k > a1 && k < a2) || (!sweep && k < a1 && k > a2)) out.push([cx + r * Math.cos(k), cy + r * Math.sin(k)]);
  }
  return out;
}

const glyphs = Object.entries(ICONS) as [string, { strokes: readonly string[]; fills?: readonly string[] }][];

describe("the Mewla glyphs", () => {
  test("every glyph stays inside the grid, its stroke included", () => {
    for (const [name, glyph] of glyphs) {
      for (const d of glyph.strokes) {
        const b = bounds(d);
        // A 1.5 stroke reaches 0.75 past the line: the line itself keeps 1.5 from the edge.
        expect({ name, ok: b.minX >= 1.5 - 0.01 && b.minY >= 1.5 - 0.01 && b.maxX <= 22.5 + 0.01 && b.maxY <= 22.5 + 0.01 }).toEqual({ name, ok: true });
      }
      for (const d of glyph.fills ?? []) {
        const b = bounds(d);
        expect({ name, ok: b.minX >= 0.75 - 0.01 && b.minY >= 0.75 - 0.01 && b.maxX <= 23.25 + 0.01 && b.maxY <= 23.25 + 0.01 }).toEqual({ name, ok: true });
      }
    }
  });

  test("numbers have at most two decimals and no exponent", () => {
    for (const [name, glyph] of glyphs) {
      const bad = [...glyph.strokes, ...(glyph.fills ?? [])].flatMap((d) => d.match(/\d+\.\d{3,}|\de-?\d/g) ?? []);
      expect({ name, bad }).toEqual({ name, bad: [] });
    }
  });

  test("the Canvas copy draws what the SVG source draws", () => {
    for (const [name, glyph] of Object.entries(KIT)) {
      expect({ name, glyph }).toEqual({ name, glyph: ICONS[name as keyof typeof ICONS] });
    }
  });

  test("the Mac's shell glyphs are in the set", () => {
    for (const name of ["contract", "running", "sidebar-left", "sidebar-right", "waiting", "expand", "sessions", "desktop", "calendar", "settings", "brain"]) {
      expect(name in ICONS && name in KIT).toBe(true);
    }
  });
});
