# Play listing (en-US), from mewla.ai

App name: Mewla
Default language: English (United States). App, Free.
Category: Productivity. Contact: support@mewla.ai. Website: https://mewla.ai
Privacy policy: https://mewla.ai/privacy/  (exists, last updated 30 Nov 2026)

Short description (80 max): short-description.txt. Full description (4000 max): full-description.txt.
`android-play-listing.yml` puts both and the pictures below on Play; nothing else there is written.

Graphics (this folder): icon-512.png; feature-1024x500.png; phone-1..7 (1080x1920), tablet7-1..6 and tablet10-1..6 (1920x1080; without the last picture, whose headline says "phone"). The same pictures as the App Store's (../app-store-listing), with the Android app in an Android frame. ../store-art/render.sh draws them; ../store-art/README.md says how.

## Data safety (grounded in https://mewla.ai/privacy/, docs/security-and-privacy.md, and the Play manifest)
Permissions in the Play build: INTERNET, ACCESS_NETWORK_STATE, CAMERA (QR scan only, optional feature), POST_NOTIFICATIONS, USE_EXACT_ALARM (calendar reminders), USE_FULL_SCREEN_INTENT, RECEIVE_BOOT_COMPLETED, VIBRATE. No install-packages, no accessibility, no Phone use.
- Collects/shares: the app talks only to computers the person pairs; the developer receives none of the content. Declare:
  - Device or other IDs: a random app id sent once a day with platform, OS major version and app version as an anonymous usage count (through the paired computer, off when the computer has counts off). Collected, optional (can be turned off in Settings > Privacy), purpose Analytics, not shared.
  - Device or other IDs (push token, FCM/Expo): sent to the person's own computer to deliver notifications; Expo and Google deliver them. Purpose App functionality; not shared beyond service providers.
  - Camera: the image is processed on the phone for QR pairing and not collected (no Photos/Camera data type).
- Data encrypted in transit: yes. Users can request deletion: uninstalling deletes on-device data; turning counts off deletes unsent counts. No account in the app.
- Friends (Labs, off by default) shows a handle and posts to other Friends users: user-generated content: the content-rating questionnaire must say users can interact/share content. Play's UGC policy wants in-app report and block: blocking exists in Friends; verify "report" before production.

### SDK-collected data to declare (Google's own disclosures, read 2026-12-07)
- ML Kit barcode scanning (bundled; https://developers.google.com/ml-kit/android-data-disclosure): device info (manufacturer, model, OS), app info (package name, versions), per-installation identifiers, performance metrics, error codes. Purpose: diagnostics and analytics (Google). Encrypted in transit; not given to third parties.
- Firebase Cloud Messaging + Installations (https://firebase.google.com/docs/android/play-data-disclosure): app version, Firebase user agent (device OS/model/brand), Firebase installation ID. Purpose: delivering messages, and Google's service measurement. Encrypted in transit; no third-party transfer except sub-processors.
Map to Play categories: Device or other IDs (install IDs, random app id, push token); App info and performance > Diagnostics (ML Kit performance/error codes) and Device info; all "collected", none "shared" (Google acts as service provider), encrypted in transit; purposes App functionality, Analytics. Camera and notifications are permissions, not data types.
