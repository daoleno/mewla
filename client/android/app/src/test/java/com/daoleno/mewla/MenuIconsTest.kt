package com.daoleno.mewla

import android.graphics.drawable.Drawable
import android.view.Menu
import android.view.MenuItem
import java.lang.reflect.Proxy
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Test

/** The phone draws an app's icon only for an item in `textAssist`: an item left in another group is an empty place again. */
class MenuIconsTest {
  private class Row(var group: Int, val id: Int, val order: Int, val title: String, var icon: Drawable? = null, var enabled: Boolean = true)
  private class Picture : Drawable() {
    override fun draw(canvas: android.graphics.Canvas) = Unit
    override fun setAlpha(alpha: Int) = Unit
    override fun setColorFilter(filter: android.graphics.ColorFilter?) = Unit
    @Deprecated("") override fun getOpacity() = 0
  }

  private val rows = mutableListOf<Row>()

  private fun item(row: Row): MenuItem = Proxy.newProxyInstance(javaClass.classLoader, arrayOf(MenuItem::class.java)) { self, method, args ->
    when (method.name) {
      "getItemId" -> row.id
      "getGroupId" -> row.group
      "getOrder" -> row.order
      "getTitle" -> row.title
      "getIcon" -> row.icon
      "isEnabled" -> row.enabled
      "setIcon" -> { row.icon = args[0] as Drawable?; self }
      "setEnabled" -> { row.enabled = args[0] as Boolean; self }
      else -> error(method.name)
    }
  } as MenuItem

  /** As the system's own menu: rows stand by their order. */
  private val menu = Proxy.newProxyInstance(javaClass.classLoader, arrayOf(Menu::class.java)) { _, method, args ->
    when (method.name) {
      "size" -> rows.size
      "getItem" -> item(rows[args[0] as Int])
      "removeItem" -> { rows.remove(rows.first { it.id == args[0] }); null }
      "add" -> Row(args[0] as Int, args[1] as Int, args[2] as Int, args[3].toString()).let { row ->
        rows.add(rows.indexOfLast { it.order <= row.order } + 1, row)
        item(row)
      }
      else -> error(method.name)
    }
  } as Menu

  @Test fun eachOfTheAppsItemsWithAnIconIsInTheGroupThatIsDrawn() {
    val comic = Picture()
    val copy = Picture()
    rows += listOf(Row(0, android.R.id.copy, 0, "Copy"), Row(1, 0x10000, 50, "Make a comic", comic), Row(1, 0x10001, 51, "Copy message", copy, enabled = false), Row(0, 0, 100, "Translate"))
    assertTrue(MenuIcons.show(menu))
    assertEquals(listOf("Copy", "Make a comic", "Copy message", "Translate"), rows.map { it.title })
    assertEquals(listOf(0, android.R.id.textAssist, android.R.id.textAssist, 0), rows.map { it.group })
    assertSame(comic, rows[1].icon)
    assertSame(copy, rows[2].icon)
    assertEquals(listOf(true, false), rows.subList(1, 3).map { it.enabled })
    // Again, as every change of the selection asks: nothing moves, so the menu is not laid out anew.
    assertFalse(MenuIcons.show(menu))
  }

  @Test fun anIconThatLoadsLateFollows() {
    rows += Row(1, 0x10000, 50, "Make a comic")
    assertFalse(MenuIcons.show(menu))
    rows[0] = Row(1, 0x10000, 50, "Make a comic", Picture())
    assertTrue(MenuIcons.show(menu))
    assertEquals(android.R.id.textAssist, rows[0].group)
  }

  @Test fun theSystemsOwnAndOtherAppsItemsStay() {
    rows += listOf(Row(0, android.R.id.copy, 0, "Copy", Picture()), Row(0, 0, 100, "Translate", Picture()))
    assertFalse(MenuIcons.show(menu))
    assertEquals(listOf(0, 0), rows.map { it.group })
  }
}
