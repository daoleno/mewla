package com.daoleno.mewla.update

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class PlayUpdateRulesTest {
  private fun snapshot(
    availability: PlayAvailability = PlayAvailability.AVAILABLE,
    install: PlayInstall = PlayInstall.UNKNOWN,
    flexible: Boolean = true,
    code: Int = 46199,
    received: Long = 0,
    total: Long = 0,
  ) = PlaySnapshot(availability, install, flexible, code, received, total)

  @Test fun anUpdatePlayOffersAsFlexibleIsOffered() {
    assertEquals(PlayStatus("available", 46199), PlayUpdateRules.status(snapshot()))
  }

  @Test fun nothingNewOrNothingFlexibleIsNothing() {
    assertEquals(PlayStatus("none"), PlayUpdateRules.status(snapshot(availability = PlayAvailability.NOT_AVAILABLE, code = 0)))
    assertEquals(PlayStatus("none"), PlayUpdateRules.status(snapshot(availability = PlayAvailability.UNKNOWN)))
    assertEquals(PlayStatus("none"), PlayUpdateRules.status(snapshot(flexible = false)))
    assertEquals(PlayStatus("none"), PlayUpdateRules.status(snapshot(code = 0)))
  }

  @Test fun aDownloadUnderWayCarriesItsBytes() {
    val status = PlayUpdateRules.status(snapshot(availability = PlayAvailability.IN_PROGRESS, install = PlayInstall.DOWNLOADING, received = 40, total = 100))
    assertEquals(PlayStatus("downloading", 46199, 40, 100), status)
    assertEquals(status, PlayUpdateRules.status(snapshot(install = PlayInstall.PENDING, received = 40, total = 100)))
  }

  @Test fun aDownloadThatFinishedWhileTheAppWasAwayIsDownloaded() {
    assertEquals(PlayStatus("downloaded", 46199), PlayUpdateRules.status(snapshot(availability = PlayAvailability.IN_PROGRESS, install = PlayInstall.DOWNLOADED)))
    assertEquals(PlayStatus("downloaded", 46199), PlayUpdateRules.status(snapshot(availability = PlayAvailability.IN_PROGRESS, install = PlayInstall.INSTALLING)))
  }

  @Test fun anInstalledOrFailedOneIsSaidAsThat() {
    assertEquals(PlayStatus("none"), PlayUpdateRules.status(snapshot(install = PlayInstall.INSTALLED)))
    assertEquals("failed", PlayUpdateRules.status(snapshot(install = PlayInstall.FAILED)).status)
  }

  @Test fun installEventsFollowTheDownload() {
    assertEquals(PlayStatus("downloading", 46199, 10, 100), PlayUpdateRules.status(PlayInstall.DOWNLOADING, 10, 100, 46199))
    assertEquals(PlayStatus("downloaded", 46199), PlayUpdateRules.status(PlayInstall.DOWNLOADED, 100, 100, 46199))
    assertEquals(PlayStatus("failed", 46199, message = "The update failed. (-100)"), PlayUpdateRules.status(PlayInstall.FAILED, 0, 0, 46199, errorCode = -100))
    assertEquals(PlayStatus("failed", 46199, message = "The update failed."), PlayUpdateRules.status(PlayInstall.FAILED, 0, 0, 46199))
  }

  @Test fun aDownloadPlayCancelledIsTheUpdateAgain() {
    assertEquals(PlayStatus("available", 46199), PlayUpdateRules.status(PlayInstall.CANCELED, 0, 0, 46199))
    assertEquals(PlayStatus("none"), PlayUpdateRules.status(PlayInstall.CANCELED, 0, 0, null))
  }

  @Test fun thePersonsAnswerToPlaysDialog() {
    assertEquals("downloading", PlayUpdateRules.afterDialog(PlayDialog.ACCEPTED, 46199).status)
    // Declining is not a failure: the update stays there to start again.
    assertEquals(PlayStatus("available", 46199), PlayUpdateRules.afterDialog(PlayDialog.DECLINED, 46199))
    assertEquals("failed", PlayUpdateRules.afterDialog(PlayDialog.FAILED, 46199).status)
  }

  @Test fun anUnownedBuildOrAPhoneWithoutPlayShowsNothingAndABusyPlayIsAFailedCheck() {
    assertTrue(PlayUpdateRules.hides(PlayProblem.APP_NOT_OWNED))
    assertTrue(PlayUpdateRules.hides(PlayProblem.PLAY_UNAVAILABLE))
    assertFalse(PlayUpdateRules.hides(PlayProblem.OTHER))
    assertEquals(mapOf("status" to "unsupported"), PlayUpdateRules.unsupported().toMap())
  }

  @Test fun theMapTheAppReadsCarriesOnlyWhatIsKnown() {
    assertEquals(mapOf("status" to "downloading", "versionCode" to 46199, "received" to 5L, "total" to 9L), PlayStatus("downloading", 46199, 5, 9).toMap())
    assertEquals(mapOf("status" to "none"), PlayStatus("none").toMap())
  }

  @Test fun anInstallPlayDidNotMakeAndNothingToOfferShowsNothing() {
    val none = PlayStatus("none")
    assertEquals(PlayUpdateRules.unsupported(), PlayUpdateRules.forInstaller(none, null))
    assertEquals(PlayUpdateRules.unsupported(), PlayUpdateRules.forInstaller(none, "com.google.android.packageinstaller"))
    // From Play (also internal app sharing and test tracks): up to date is up to date.
    assertEquals(none, PlayUpdateRules.forInstaller(none, "com.android.vending"))
    // An update Play offers is shown whoever installed the app.
    assertEquals(PlayStatus("available", 46199), PlayUpdateRules.forInstaller(PlayStatus("available", 46199), null))
    assertEquals(PlayStatus("downloaded", 46199), PlayUpdateRules.forInstaller(PlayStatus("downloaded", 46199), "adb"))
  }
}
