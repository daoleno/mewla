import { describe, expect, test } from "bun:test";
import { sentFileKind } from "./sentFile";

describe("sentFileKind", () => {
  test("names a file by what a person knows it as, from its type or its extension", () => {
    expect(sentFileKind({ name: "Quarterly-Export-4f9e21ab.xlsx", mimeType: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet" })).toBe("Spreadsheet");
    expect(sentFileKind({ name: "data.csv" })).toBe("Spreadsheet");
    expect(sentFileKind({ name: "brief", mimeType: "application/pdf" })).toBe("PDF");
    expect(sentFileKind({ name: "Deck.KEY" })).toBe("Slides");
    expect(sentFileKind({ name: "notes.docx" })).toBe("Document");
    expect(sentFileKind({ name: "logs.tar.gz" })).toBe("Archive");
    expect(sentFileKind({ name: "转写-逐字稿.md", mimeType: "text/markdown" })).toBe("Markdown");
    expect(sentFileKind({ name: "main.go" })).toBe("Code");
    expect(sentFileKind({ name: "run.log" })).toBe("Text");
    expect(sentFileKind({ name: "memo.mp3", mimeType: "audio/mpeg" })).toBe("Audio");
  });

  test("an unknown file says its extension, and a name without one says File", () => {
    expect(sentFileKind({ name: "model.gguf" })).toBe("GGUF");
    expect(sentFileKind({ name: "README" })).toBe("File");
  });
});
