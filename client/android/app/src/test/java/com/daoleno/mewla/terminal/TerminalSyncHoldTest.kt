package com.daoleno.mewla.terminal

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class TerminalSyncHoldTest {
  @Test fun plainOutputShowsAtOnce() {
    val sync = TerminalSyncHold()
    assertEquals(TerminalSyncHold.Step.SHOW, sync.written(false))
    assertFalse(sync.held)
  }

  @Test fun aClearAndRedrawInSeveralWritesIsShownOnceWhole() {
    // Codex after a resize: ESC[?2026h ESC[2J in one write, the redraw in the next ones, ESC[?2026l in the last.
    val sync = TerminalSyncHold()
    assertEquals(TerminalSyncHold.Step.START, sync.written(true))
    assertEquals(TerminalSyncHold.Step.KEEP, sync.written(true))
    assertEquals(TerminalSyncHold.Step.KEEP, sync.written(true))
    assertTrue(sync.held)
    // The mode reset (or a RIS, or a resize, which end it in the VT): the whole new screen shows.
    assertEquals(TerminalSyncHold.Step.SHOW, sync.written(false))
    assertFalse(sync.held)
  }

  @Test fun theCapEndsAHoldThatIsNeverLetGo() {
    // A program killed mid-frame: the cap ends it, the view ends the mode in the VT and shows the screen.
    val sync = TerminalSyncHold()
    sync.written(true)
    assertTrue(sync.end())
    assertFalse(sync.held)
    // With the mode ended in the VT, what is typed next shows at once: no second hold, no update a second.
    assertEquals(TerminalSyncHold.Step.SHOW, sync.written(false))
    assertFalse(sync.end())
  }

  @Test fun aProgramThatAsksAgainAfterTheCapIsHeldAgain() {
    val sync = TerminalSyncHold()
    sync.written(true)
    sync.end()
    assertEquals(TerminalSyncHold.Step.START, sync.written(true))
  }
}
