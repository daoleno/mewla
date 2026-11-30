package com.daoleno.mewla.appupdate

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class SilentUpdateTest {
  @Test
  fun onlyANewerReleaseIsInstalled() {
    assertTrue(SilentUpdate.isNewer("0.4.41", "0.4.40"))
    assertTrue(SilentUpdate.isNewer("0.5.0", "0.4.99"))
    assertTrue(SilentUpdate.isNewer("0.4.40", "0.4.40-beta.2"))
    assertFalse(SilentUpdate.isNewer("0.4.40", "0.4.40"))
    assertFalse(SilentUpdate.isNewer("0.4.39", "0.4.40"))
    assertFalse(SilentUpdate.isNewer("0.4.40-beta.1", "0.4.40"))
  }
}
