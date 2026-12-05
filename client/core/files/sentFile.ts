/**
 * What kind of file a sent message carries, in one word for its card (soft-final SPEC §1.7): what a person knows a
 * file as (a spreadsheet, a PDF), from its type or else its name's extension; "File" when neither says.
 */
export function sentFileKind(file: { name: string; mimeType?: string }): string {
  const type = (file.mimeType ?? "").toLowerCase().split(";", 1)[0]!.trim();
  const ext = /\.([a-z0-9]{1,8})$/i.exec(file.name.trim())?.[1]?.toLowerCase() ?? "";
  if (type === "application/pdf" || ext === "pdf") return "PDF";
  if (/spreadsheet|ms-excel|csv/.test(type) || ["xlsx", "xls", "xlsm", "csv", "tsv", "numbers", "ods"].includes(ext)) return "Spreadsheet";
  if (/presentation|powerpoint/.test(type) || ["pptx", "ppt", "key", "odp"].includes(ext)) return "Slides";
  if (/wordprocessing|msword|rtf/.test(type) || ["docx", "doc", "pages", "odt", "rtf"].includes(ext)) return "Document";
  if (/zip|tar|gzip|compressed|x-7z|x-rar/.test(type) || ["zip", "tar", "gz", "tgz", "7z", "rar", "xz", "bz2"].includes(ext)) return "Archive";
  if (type.startsWith("audio/")) return "Audio";
  if (type.startsWith("video/")) return "Video";
  if (type === "text/markdown" || ["md", "markdown"].includes(ext)) return "Markdown";
  if (["json", "yaml", "yml", "toml", "xml", "html", "htm", "css", "js", "ts", "tsx", "jsx", "py", "go", "rs", "java", "kt", "swift", "c", "h", "cpp", "sh", "sql", "rb"].includes(ext)) return "Code";
  if (type.startsWith("text/") || ["txt", "log"].includes(ext)) return "Text";
  return ext ? ext.toUpperCase() : "File";
}
