import { describe, expect, test } from "bun:test";
import type { ActivityTimelineItem } from "./activityTypes";
import { buildTimeline } from "./model";
import { pictureKey, samePictures, sentPictureBox, sentPictures, threadPictures, toolPictureBox, toolPictures } from "./threadPictures";
import type { MessageTimelineItem, TimelineItem } from "./types";

const message = (id: string, role: "user" | "assistant", body: string, attachments: MessageTimelineItem["attachments"] = []): MessageTimelineItem => ({ type: "message", id, role, body, attachments });
const tool = (id: string, patch: Partial<ActivityTimelineItem>): ActivityTimelineItem => ({ type: "activity", id, title: "Took a screenshot", tone: "success", icon: "image", ...patch });

describe("the pictures of a thread", () => {
  test("sent pictures are the attachments that are images; other files stay files", () => {
    const files = [
      { name: "shot.png", path: "/state/uploads/shot.png" },
      { name: "report.pdf", path: "/state/uploads/report.pdf", mimeType: "application/pdf" },
      { name: "clip", path: "/state/uploads/clip", mimeType: "image/jpeg" },
    ];
    expect(sentPictures(files).map((file) => file.name)).toEqual(["shot.png", "clip"]);
  });

  test("a picture Claude read is its Read row's picture; a text file it read is none", () => {
    const read = (id: string, seq: number, path: string) => ({ id, seq, kind: "tool", tool_name: "Read", title: "Tool", input: JSON.stringify({ file_path: path }), files: [path], status: "done", source: "claude_transcript" });
    const items = buildTimeline([read("r1", 1, "/repo/shots/login.png"), { id: "m1", seq: 2, kind: "agent_message", role: "assistant", body: "Done." }, read("r2", 3, "/repo/notes.md")]);
    expect(items.flatMap((item) => (item.type === "activity" ? toolPictures(item) : []))).toEqual(["/repo/shots/login.png"]);
  });

  test("the viewer steps through every picture of the thread in the order the thread shows them", () => {
    const items: TimelineItem[] = [
      message("u1", "user", "What is on this?", [{ name: "shot.png", path: "/state/uploads/shot.png" }]),
      tool("t1", { previewPath: "/tmp/screen.png" }),
      message("a1", "assistant", "Here: ![the page](page.png)\n\nAnd again ![the page](page.png)"),
    ];
    expect(threadPictures(items)).toEqual([
      { key: pictureKey("u1", "/state/uploads/shot.png"), src: "/state/uploads/shot.png", alt: "shot.png" },
      { key: pictureKey("t1", "/tmp/screen.png"), src: "/tmp/screen.png", alt: "Took a screenshot" },
      { key: pictureKey("a1", "page.png"), src: "page.png", alt: "the page" },
    ]);
  });

  test("a reply that grows without a new picture leaves the pictures as they were", () => {
    const before = threadPictures([message("a1", "assistant", "![a](a.png) Look")]);
    expect(samePictures(before, threadPictures([message("a1", "assistant", "![a](a.png) Look here, the button")]))).toBe(true);
    expect(samePictures(before, threadPictures([message("a1", "assistant", "![a](a.png) Look ![b](b.png)")]))).toBe(false);
  });
});

describe("toolPictureBox", () => {
  test("the mock's thumbnails: 96 x 170 tall, 200 x 125 wide; 96 x 125 while it reads, so two side by side keep one line", () => {
    expect(toolPictureBox(true)).toEqual({ width: 96, height: 170 });
    expect(toolPictureBox(false)).toEqual({ width: 200, height: 125 });
    expect(toolPictureBox(undefined)).toEqual({ width: 96, height: 125 });
    // A phone column at 390: 334 pt beside the row's 24 pt inset; two reading pictures and their 8 pt gap fit.
    expect(toolPictureBox(undefined).width * 2 + 8).toBeLessThan(334 - 24);
  });
});

describe("sentPictureBox", () => {
  test("a picture sent alone keeps its shape: a phone's screenshot stays tall, a wide one wide, within bounds", () => {
    expect(sentPictureBox(null)).toEqual({ width: 168, height: 126 });
    expect(sentPictureBox({ width: 1272, height: 2772 })).toEqual({ width: 112, height: 200 });
    expect(sentPictureBox({ width: 900, height: 1200 })).toEqual({ width: 150, height: 200 });
    expect(sentPictureBox({ width: 1600, height: 900 })).toEqual({ width: 232, height: 131 });
    expect(sentPictureBox({ width: 3000, height: 500 })).toEqual({ width: 232, height: 112 });
    expect(sentPictureBox({ width: 800, height: 800 })).toEqual({ width: 232, height: 200 });
  });
});
