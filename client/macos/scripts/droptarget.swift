// A window that takes a file dropped on it and writes where it came from, for the permission guide's walk
// (permission-guide-walk.sh): what a drag from the panel's icon carries, as System Settings' list would get it.
//   swift droptarget.swift <out file> <x> <y> <width> <height>
// Global points, top left origin. Floats above other windows; each drop writes the dropped file URLs' paths, one a
// line, to <out file>. Quits on SIGTERM.
import AppKit

let a = CommandLine.arguments
guard a.count == 6, let x = Double(a[2]), let y = Double(a[3]), let w = Double(a[4]), let h = Double(a[5]) else {
  FileHandle.standardError.write("usage: droptarget <out file> <x> <y> <width> <height>\n".data(using: .utf8)!)
  exit(2)
}
let out = URL(fileURLWithPath: a[1])

final class Target: NSView {
  override init(frame: NSRect) {
    super.init(frame: frame)
    registerForDraggedTypes([.fileURL])
    wantsLayer = true
    layer?.backgroundColor = NSColor.systemTeal.withAlphaComponent(0.4).cgColor
  }
  required init?(coder: NSCoder) { nil }
  override func draggingEntered(_ sender: NSDraggingInfo) -> NSDragOperation { .copy }
  override func performDragOperation(_ sender: NSDraggingInfo) -> Bool {
    let urls = sender.draggingPasteboard.readObjects(forClasses: [NSURL.self], options: [.urlReadingFileURLsOnly: true]) as? [URL] ?? []
    try? (urls.map(\.path).joined(separator: "\n") + "\n").write(to: out, atomically: true, encoding: .utf8)
    return !urls.isEmpty
  }
}

let app = NSApplication.shared
app.setActivationPolicy(.accessory)
let top = NSScreen.screens.first?.frame.height ?? 768
let window = NSWindow(contentRect: NSRect(x: x, y: top - y - h, width: w, height: h), styleMask: [.borderless], backing: .buffered, defer: false)
window.level = .floating
window.contentView = Target(frame: NSRect(x: 0, y: 0, width: w, height: h))
window.title = "Drop target"
window.orderFrontRegardless()
signal(SIGTERM) { _ in exit(0) }
app.run()
