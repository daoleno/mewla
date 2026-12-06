/**
 * Reading client/ui's source for the craft lints (core/stateMatrix.test.ts, core/touchTargets.test.ts): the opening tag
 * of each pressable, `<Button …>` and `<View … onPress=…>`, braces balanced, with its line.
 */
export function pressables(source: string): { line: number; tag: string }[] {
  const found: { line: number; tag: string }[] = [];
  const start = /<(Button|View)\b/g;
  for (let m = start.exec(source); m; m = start.exec(source)) {
    let depth = 0;
    let k = m.index + 1;
    for (; k < source.length; k++) {
      const c = source[k];
      if (c === "{") depth++;
      else if (c === "}") depth--;
      else if (c === ">" && depth === 0 && source[k - 1] !== "=") break;
    }
    const tag = source.slice(m.index, k + 1);
    if (m[1] === "View" && !/\bonPress=/.test(tag)) continue;
    found.push({ line: source.slice(0, m.index).split("\n").length, tag });
  }
  return found;
}
