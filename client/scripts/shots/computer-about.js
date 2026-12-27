// A computer's page for each case (--entry ui/fixture/ComputerPageApp.tsx): the computer in use, one reached through
// it, one paired as well, one offline, and the two that took back their yes (paired, and not).
await app.waitFor("id:home-cat", { timeout: 20000 });
await app.press("id:home-cat");
await app.waitFor("id:computer-s1", { timeout: 10000 });
const cases = [["in-use", "id:computer-s1"], ["through", `id:peer-${"1".repeat(64)}`], ["paired", "id:computer-s2"], ["offline", "id:computer-s3"], ["refused", "id:computer-s4"], ["refused-through", `id:peer-${"2".repeat(64)}`]];
const only = globalThis.CASES ?? cases.map(([name]) => name);
for (const [name, row] of cases.filter(([name]) => only.includes(name))) {
  await app.waitFor(row, { timeout: 10000 });
  await app.scrollTo?.(row);
  await app.press(row);
  await app.waitFor("id:computer-detail");
  await app.wait(1200);
  await shot(name);
  await app.back();
}
