// One key pressed and let go through the system's event stream, as a person's keyboard (permission-guide-walk.sh): it
// goes to whatever window has the keyboard.
//   swift key.swift <virtual key code>      36 Return, 53 Escape
import CoreGraphics
import Foundation

guard CommandLine.arguments.count == 2, let code = CGKeyCode(CommandLine.arguments[1]) else {
  FileHandle.standardError.write("usage: key <virtual key code>\n".data(using: .utf8)!)
  exit(2)
}
CGEvent(keyboardEventSource: nil, virtualKey: code, keyDown: true)?.post(tap: .cghidEventTap)
usleep(60_000)
CGEvent(keyboardEventSource: nil, virtualKey: code, keyDown: false)?.post(tap: .cghidEventTap)
usleep(100_000)
