import { describe, expect, open, test, type App } from "nsh/test";

// An answer (daemon/genui answer.go) drawn with the card's real parts (fixture/genui, generated from shell.tsx): every
// part shows with no styling of its own, tiles sit two to a row on a phone, and a control's state reaches the prose.
const APP = "../../fixture/genui/AnswerApp.tsx";

function at(app: App, query: string) {
  const place = app.layout(query);
  if (!place) throw new Error(`${query} is not on screen`);
  return place;
}

describe("an answer's parts", () => {
  test("Android names the plots and sliders while keeping the ticks and selected data", async () => {
    const app = await open(APP, { width: 390, height: 2400, platform: "android" });
    expect(app.count("role:image[Visits]")).toBe(1);
    expect(app.count("role:image[web]")).toBe(1);
    expect(app.accessibility("role:adjustable[Visits]")?.value).toBe("4");
    expect(app.accessibility("role:adjustable[Amount in dollars]")?.value).toBe("40");
    expect(app.texts().join(" ")).toContain("Fri web 27 app 19");
    expect(app.texts().join(" ")).toContain("Mon Tue Wed Thu Fri");

    const ios = await open(APP, { width: 390, height: 2400, platform: "ios" });
    expect(ios.accessibility()?.children.find(node => node.role === "image")?.name).toContain("Mon Tue Wed Thu Fri");
    expect(ios.accessibility("role:adjustable[Visits]")?.value).toBe("4");
  });

  test("show with their defaults; tiles two to a row; a choice reaches the prose", async () => {
    const app = await open(APP, { width: 390, height: 2400 });
    await app.screenshot("/tmp/genui-answer-parts.png").catch((e) => console.log("no shot:", String(e)));
    const visits = at(app, "text:1,204");
    const signups = at(app, "text:86");
    expect(Math.round(signups.y)).toBe(Math.round(visits.y));
    expect(signups.x).toBeGreaterThan(visits.x);
    const amount = at(app, "text:−4% vs last week");
    expect(amount.y).toBeGreaterThan(visits.y + 20);
    expect(app.texts().join(" ")).toContain("nothing picked");
    await app.press("text:M");
    expect(app.texts().join(" ")).toContain("M picked");
  });
});
