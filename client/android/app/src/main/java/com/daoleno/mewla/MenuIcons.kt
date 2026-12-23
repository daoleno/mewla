package com.daoleno.mewla

import android.app.Activity
import android.content.res.ColorStateList
import android.graphics.Rect
import android.util.TypedValue
import android.view.ActionMode
import android.view.Menu
import android.view.MenuItem
import android.view.View
import com.longbridge.nsh.NshView

/**
 * The app's page, whose text selection menus carry the icons of the app's own items ("Make a comic", "Copy message").
 * OPPO, Xiaomi and Samsung draw an icon on every line behind the menu's arrow and left ours empty (owner 2026-12-23);
 * stock Android draws none there. NSH 0.10 gives Android's menu the words alone, not a MenuItem's `icon`, so they are set
 * here by the words, as the menu is made: the system measures its lines once, and an icon set later cuts the words
 * short. Once Mewla is on an NSH with longbridge/nsh#7428, delete this class and its two drawables.
 */
class MenuIconsView(private val activity: Activity) : NshView(activity) {
  override fun startActionModeForChild(originalView: View, callback: ActionMode.Callback, type: Int): ActionMode? =
    super.startActionModeForChild(originalView, if (type == ActionMode.TYPE_FLOATING) WithIcons(callback) else callback, type)

  private inner class WithIcons(private val of: ActionMode.Callback) : ActionMode.Callback2() {
    override fun onCreateActionMode(mode: ActionMode, menu: Menu): Boolean = of.onCreateActionMode(mode, menu).also { setIcons(menu) }
    override fun onPrepareActionMode(mode: ActionMode, menu: Menu): Boolean = of.onPrepareActionMode(mode, menu)
    override fun onActionItemClicked(mode: ActionMode, item: MenuItem): Boolean = of.onActionItemClicked(mode, item)
    override fun onDestroyActionMode(mode: ActionMode) = of.onDestroyActionMode(mode)
    override fun onGetContentRect(mode: ActionMode, view: View, outRect: Rect) =
      if (of is ActionMode.Callback2) of.onGetContentRect(mode, view, outRect) else super.onGetContentRect(mode, view, outRect)
  }

  private fun setIcons(menu: Menu) {
    for (at in 0 until menu.size()) {
      val item = menu.getItem(at)
      val icon = MenuIcons.ICONS[item.title?.toString()] ?: continue
      if (item.icon == null) item.icon = activity.getDrawable(icon)?.mutate()?.apply { setTintList(wordsColor()) }
    }
  }

  /** The menu is light or dark as the activity's theme is, and so are its words. */
  private fun wordsColor(): ColorStateList {
    val value = TypedValue()
    activity.theme.resolveAttribute(android.R.attr.textColorPrimary, value, true)
    return if (value.resourceId != 0) activity.getColorStateList(value.resourceId) else ColorStateList.valueOf(value.data)
  }
}

object MenuIcons {
  /** By the item's words, as client/ui/chat/Timeline.tsx writes them (MenuIconsTest holds them together). */
  val ICONS = mapOf("Make a comic" to R.drawable.menu_comic, "Copy message" to R.drawable.menu_copy)
}
