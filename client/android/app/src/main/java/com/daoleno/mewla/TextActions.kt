package com.daoleno.mewla

import android.content.Context
import android.content.Intent
import android.graphics.Rect
import android.view.ActionMode
import android.view.Menu
import android.view.MenuItem
import android.view.View
import com.longbridge.nsh.NshView

/**
 * The app's page, whose menus on a message's selected words keep what Android's own menu has there: Share, and the other
 * apps' text actions (Translate and the like). NSH's `contextMenu` (0.12) puts the app's items (Reply, Copy message, Make
 * a comic) in place of the system's, and has a role for Copy and Select all alone. What is added here NSH's own handler
 * carries out: it knows both by what they are, not by who put them in the menu. A text without items of the app keeps
 * the system's menu, which has them already.
 */
class TextActionsView(context: Context) : NshView(context) {
  override fun startActionModeForChild(originalView: View, callback: ActionMode.Callback, type: Int): ActionMode? =
    super.startActionModeForChild(originalView, if (type == ActionMode.TYPE_FLOATING) WithActions(context, callback) else callback, type)

  private class WithActions(private val context: Context, private val of: ActionMode.Callback) : ActionMode.Callback2() {
    private val share by lazy { TextActions.shareLabel() }
    private val others by lazy { TextActions.installed(context) }

    override fun onCreateActionMode(mode: ActionMode, menu: Menu): Boolean = of.onCreateActionMode(mode, menu).also { TextActions.add(menu, share, others) }
    // NSH empties and fills an open menu whose items change, then asks for this.
    override fun onPrepareActionMode(mode: ActionMode, menu: Menu): Boolean = of.onPrepareActionMode(mode, menu).let { TextActions.add(menu, share, others) || it }
    override fun onActionItemClicked(mode: ActionMode, item: MenuItem): Boolean = of.onActionItemClicked(mode, item)
    override fun onDestroyActionMode(mode: ActionMode) = of.onDestroyActionMode(mode)
    override fun onGetContentRect(mode: ActionMode, view: View, outRect: Rect) =
      if (of is ActionMode.Callback2) of.onGetContentRect(mode, view, outRect) else super.onGetContentRect(mode, view, outRect)
  }
}

/** One of the other apps' actions on a text: its name and what opens it. */
class TextAction(val label: CharSequence, val intent: Intent?)

object TextActions {
  /** NSH's ids for the app's items start here (SelectableView's APP_ITEM); the system's are above 0x01000000. */
  private val APP_ITEMS = 0x10000..0x1ffff

  /** After the app's items, which NSH orders from 50 on. */
  private const val AFTER = 200

  /** Puts Share after Select all, and the others last, in a menu of the app's items that lacks them; true if any was added. */
  fun add(menu: Menu, share: CharSequence?, others: List<TextAction>): Boolean {
    val items = (0 until menu.size()).map(menu::getItem)
    if (items.none { it.itemId in APP_ITEMS } || items.any { it.itemId == android.R.id.shareText || it.order >= AFTER }) return false
    if (share != null) menu.add(Menu.NONE, android.R.id.shareText, items.find { it.itemId == android.R.id.selectAll }?.order ?: (AFTER - 1), share)
    others.forEachIndexed { at, action ->
      menu.add(Menu.NONE, Menu.NONE, AFTER + at, action.label).setIntent(action.intent).setShowAsAction(MenuItem.SHOW_AS_ACTION_IF_ROOM)
    }
    return share != null || others.isNotEmpty()
  }

  /** Android's own word for Share, in the phone's language. */
  fun shareLabel(): CharSequence? {
    val system = android.content.res.Resources.getSystem()
    return system.getIdentifier("share", "string", "android").takeIf { it != 0 }?.let(system::getString)
  }

  /** The installed apps that act on a text (NSH's manifest declares the query). The text is theirs to read, not to change. */
  fun installed(context: Context): List<TextAction> {
    val query = Intent(Intent.ACTION_PROCESS_TEXT).setType("text/plain")
    val packages = context.packageManager
    val found = runCatching { packages.queryIntentActivities(query, 0) }.getOrDefault(emptyList())
    return found.mapNotNull { info ->
      val activity = info.activityInfo?.takeIf { it.exported && it.packageName != context.packageName } ?: return@mapNotNull null
      TextAction(info.loadLabel(packages), Intent(query).setClassName(activity.packageName, activity.name))
    }
  }
}
