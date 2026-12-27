package com.daoleno.mewla

import android.content.Context
import android.graphics.Rect
import android.view.ActionMode
import android.view.Menu
import android.view.MenuItem
import android.view.View
import com.longbridge.nsh.NshView

/**
 * The app's page, whose text selection menus show the icons of the app's own items ("Make a comic", "Copy message").
 * Android's floating toolbar draws an item's icon behind its arrow only when the item is in the group
 * `android.R.id.textAssist`; ColorOS and OxygenOS keep that rule and leave an empty place on every other line (owner
 * 2026-12-24, OnePlus). NSH 0.11 sets the icon but its own group, so the items change group here. Delete this class once
 * Mewla is on an NSH that does it itself: longbridge/nsh#7865.
 */
class MenuIconsView(context: Context) : NshView(context) {
  override fun startActionModeForChild(originalView: View, callback: ActionMode.Callback, type: Int): ActionMode? =
    super.startActionModeForChild(originalView, if (type == ActionMode.TYPE_FLOATING) WithIcons(callback) else callback, type)

  private class WithIcons(private val of: ActionMode.Callback) : ActionMode.Callback2() {
    override fun onCreateActionMode(mode: ActionMode, menu: Menu): Boolean = of.onCreateActionMode(mode, menu).also { MenuIcons.show(menu) }
    // An icon that loads late: NSH puts its item in again and asks for this.
    override fun onPrepareActionMode(mode: ActionMode, menu: Menu): Boolean = of.onPrepareActionMode(mode, menu).let { MenuIcons.show(menu) || it }
    override fun onActionItemClicked(mode: ActionMode, item: MenuItem): Boolean = of.onActionItemClicked(mode, item)
    override fun onDestroyActionMode(mode: ActionMode) = of.onDestroyActionMode(mode)
    override fun onGetContentRect(mode: ActionMode, view: View, outRect: Rect) =
      if (of is ActionMode.Callback2) of.onGetContentRect(mode, view, outRect) else super.onGetContentRect(mode, view, outRect)
  }
}

object MenuIcons {
  /** NSH's ids for the app's items start here (SelectableView's APP_ITEM); the system's are above 0x01000000. */
  private val APP_ITEMS = 0x10000..0x1ffff

  /** Puts each of the app's items that has an icon in the group whose icons are drawn, in its own place; true if any moved. */
  fun show(menu: Menu): Boolean {
    val hidden = (0 until menu.size()).map(menu::getItem).filter { it.itemId in APP_ITEMS && it.icon != null && it.groupId != android.R.id.textAssist }
    for (item in hidden) {
      menu.removeItem(item.itemId)
      menu.add(android.R.id.textAssist, item.itemId, item.order, item.title).setEnabled(item.isEnabled).icon = item.icon
    }
    return hidden.isNotEmpty()
  }
}
