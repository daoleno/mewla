package com.daoleno.mewla.terminal

/**
 * Synchronized output (mode 2026) as the view shows it. A program that sets the mode asks for what it writes until it
 * resets it to be shown as one update: Codex clears and redraws its screen that way after a resize, and the bytes can
 * come in several writes. While the mode is set the view keeps showing the screen as it was; once it is reset (or a
 * RIS or a resize ends it in the VT) the view shows the new screen. A program that never resets it (killed mid-frame,
 * or the bytes printed by `cat`) is capped as Ghostty caps it (`sync_reset_ms`, src/termio/Thread.zig): after
 * `TerminalView.SYNC_MS` the view ends the mode in the VT itself and shows the screen, so it never holds again for it.
 */
internal class TerminalSyncHold {
  enum class Step {
    /** Show what was written now. */
    SHOW,
    /** The program just set the mode: keep the screen as it was, and arm the cap. */
    START,
    /** Still held. */
    KEEP,
  }

  /** The view shows the screen as it was before the program set the mode. */
  var held = false
    private set

  /** After a write, with the VT's mode 2026 as it is now. */
  fun written(synchronized: Boolean): Step = when {
    !synchronized -> { held = false; Step.SHOW }
    held -> Step.KEEP
    else -> { held = true; Step.START }
  }

  /** The cap passed, or the view leaves (detached, a new attachment): true when it was held, so the view ends the mode and shows the screen. */
  fun end(): Boolean = held.also { held = false }
}
