package com.daoleno.mewla

import android.view.Menu
import android.view.MenuItem
import java.lang.reflect.Proxy
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

/** The app's own menu on a message's words has Share and the other apps' actions too: Android's had them, and nothing else brings them back. */
class TextActionsTest {
  private class Row(val id: Int, val order: Int, val title: String)

  private val rows = mutableListOf<Row>()

  private fun item(row: Row): MenuItem = Proxy.newProxyInstance(javaClass.classLoader, arrayOf(MenuItem::class.java)) { self, method, _ ->
    when (method.name) {
      "getItemId" -> row.id
      "getOrder" -> row.order
      "setIntent" -> self
      "setShowAsAction" -> null
      else -> error(method.name)
    }
  } as MenuItem

  /** As the system's own menu: rows stand by their order. */
  private val menu = Proxy.newProxyInstance(javaClass.classLoader, arrayOf(Menu::class.java)) { _, method, args ->
    when (method.name) {
      "size" -> rows.size
      "getItem" -> item(rows[args[0] as Int])
      "add" -> Row(args[1] as Int, args[2] as Int, args[3].toString()).let { row ->
        rows.add(rows.indexOfLast { it.order <= row.order } + 1, row)
        item(row)
      }
      else -> error(method.name)
    }
  } as Menu

  private val others = listOf(TextAction("Translate", null), TextAction("Web search", null))
  private fun fill() = rows.addAll(listOf(Row(0x10000, 50, "Reply"), Row(android.R.id.copy, 51, "Copy"), Row(android.R.id.selectAll, 52, "Select all"), Row(0x10003, 53, "Copy message")))
  private val whole = listOf("Reply", "Copy", "Select all", "Share", "Copy message", "Translate", "Web search")

  @Test fun shareStandsAfterSelectAllAndTheOtherAppsLast() {
    fill()
    assertTrue(TextActions.add(menu, "Share", others))
    assertEquals(whole, rows.map { it.title })
    // Again, as every change of the selection asks: nothing is added, so the menu is not laid out anew.
    assertFalse(TextActions.add(menu, "Share", others))
    assertEquals(whole, rows.map { it.title })
  }

  @Test fun aMenuFilledAnewWhileItIsOpenGetsThemAgain() {
    fill()
    TextActions.add(menu, "Share", others)
    rows.clear()
    fill()
    assertTrue(TextActions.add(menu, "Share", others))
    assertEquals(whole, rows.map { it.title })
  }

  @Test fun theSystemsOwnMenuIsLeftAlone() {
    rows += listOf(Row(android.R.id.copy, 0, "Copy"), Row(android.R.id.selectAll, 1, "Select all"), Row(android.R.id.shareText, 2, "Share"), Row(0, 100, "Translate"))
    assertFalse(TextActions.add(menu, "Share", others))
    assertEquals(4, rows.size)
  }

  @Test fun withoutAWordForShareTheOthersStillCome() {
    fill()
    assertTrue(TextActions.add(menu, null, others))
    assertEquals(whole - "Share", rows.map { it.title })
  }
}
