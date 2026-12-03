package com.daoleno.mewla.live

import org.junit.Assert.assertEquals
import org.junit.Test

// 12-03 owner: the tray widget resizes, and its rows follow the height (not a fixed three).
class WidgetSizeTest {
  @Test fun aTrayFitsTheRowsItsHeightHolds() {
    for (rows in 1..5) assertEquals(rows, WidgetRender.rowsFor(WidgetRender.trayHeightFor(rows)))
    assertEquals(2, WidgetRender.rowsFor(WidgetRender.trayHeightFor(3) - 1f))
    assertEquals(1, WidgetRender.rowsFor(60f))
    assertEquals(5, WidgetRender.rowsFor(1000f))
  }
}
