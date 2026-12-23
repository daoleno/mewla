package com.daoleno.mewla

import java.io.File
import org.junit.Assert.assertTrue
import org.junit.Test

/** The icons are found by the items' words: a word changed in the app alone would leave its line empty again. */
class MenuIconsTest {
  @Test
  fun theWordsAreTheAppsOwn() {
    val page = File("../../ui/chat/Timeline.tsx").readText()
    for (label in MenuIcons.ICONS.keys) assertTrue(label, page.contains("\"$label\""))
  }
}
