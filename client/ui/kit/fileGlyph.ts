import { sentFileKind } from "../../core/files/sentFile";
import type { IconName } from "../icons/Icon";

const GLYPH: Record<string, IconName> = {
  Spreadsheet: "stats", PDF: "reader", Slides: "layers", Archive: "cube", Audio: "volume", Video: "play", Code: "code",
  Markdown: "document-text", Text: "document-text", Document: "document-text",
};

/** A file's glyph, by its kind (`sentFileKind`). */
export function fileGlyph(file: { name: string; mimeType?: string }): IconName {
  return GLYPH[sentFileKind(file)] ?? "document";
}
