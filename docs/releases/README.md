# Releases

Release notes for every Mewla version, and the issues to know about now.

Run `mewla update` to move to the newest release; see
[Install](../install-daemon.md#update). Mewla for Mac updates itself from the
app; see [Mewla for Mac](../mac-app.md). Each release carries daemon archives
for Linux `amd64` and `arm64`, Apple Silicon macOS and Windows x64, the Android
`arm64` APK, `SHA256SUMS` and a signed update manifest. Stable releases also
carry Mewla for Mac, signed and notarized.

Stable tags look like `v0.4.71`; beta tags look like `v0.2.27-beta.1`.
`mewla update` and the installer pick the highest version.

## Known issues

- **Android**: in beta on Google Play; join at
  [mewla.ai/get/android](https://mewla.ai/get/android/). The APK on GitHub
  Releases is the manual fallback: Android asks you to allow installs from your
  browser or file manager, and Play Protect may warn. See
  [Install](../install-daemon.md).
- **iOS**: a [TestFlight](https://testflight.apple.com/join/nMQheDCE) beta,
  not yet on the App Store. You need Apple's TestFlight app; see
  [Install](../install-daemon.md#ios).
- **Windows**: beta.
  [Tell us how it went](https://github.com/daoleno/mewla/issues/new?title=Windows%3A%20&body=Windows%20version%3A%0A%0Amewla%20version%3A%0A%0Amewla%20doctor%3A%0A%0AWhat%20happened%3A%0A).
- **Extensions**: Slack sign-in needs this computer signed in to a Mewla
  account, and Google Workspace asks once for a Google client of your own. See
  [Extensions](../extensions.md#sign-in-availability).
- **Push notifications** are one attempt each; a missed alert is not retried.

## Release notes

<!-- release-list -->
