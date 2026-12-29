# Play listing (en-US), from mewla.ai

App name: Mewla
Default language: English (United States). App, Free.
Category: Productivity. Contact: support@mewla.ai. Website: https://mewla.ai
Privacy policy: https://mewla.ai/privacy/  (exists, last updated 30 Nov 2026)

Short description (80 max): short-description.txt. Full description (4000 max): full-description.txt.
`android-play-listing.yml` puts both and the pictures below on Play; nothing else there is written.

Graphics (this folder): icon-512.png; feature-1024x500.png; phone-1..7 (1080x1920), tablet7-1..6 and tablet10-1..6 (1920x1080; without the last picture, whose headline says "phone"). The same pictures as the App Store's (../app-store-listing), with the Android app in an Android frame. ../store-art/render.sh draws them; ../store-art/README.md says how.

## Data safety (grounded in https://mewla.ai/privacy/, docs/security-and-privacy.md, and the Play manifest)
Permissions in the Play build: INTERNET, ACCESS_NETWORK_STATE, CAMERA (QR scan, and a picture the person takes for an agent; optional feature), POST_NOTIFICATIONS, SCHEDULE_EXACT_ALARM (calendar reminders), RECEIVE_BOOT_COMPLETED, VIBRATE, and those of the phone's data (`PLAY_KINDS` in scripts/verify-aab-play.py): READ/WRITE_CONTACTS, READ/WRITE_CALENDAR, ACCESS_COARSE/FINE_LOCATION, CALL_PHONE, READ_MEDIA_AUDIO, READ_EXTERNAL_STORAGE (Android 12 and older), RECORD_AUDIO, SET_ALARM, ACCESS_NOTIFICATION_POLICY, PACKAGE_USAGE_STATS, notification access. No install-packages, no accessibility, no Phone use, no SMS, call log, health, photos, files or background location.
- Collects/shares: the app talks only to computers the person pairs; the developer receives none of the content. Declare:
  - Device or other IDs: a random app id sent once a day with platform, OS major version and app version as an anonymous usage count (through the paired computer, off when the computer has counts off). Collected, optional (can be turned off in Settings > Privacy), purpose Analytics, not shared.
  - Device or other IDs (push token, FCM/Expo): sent to the person's own computer to deliver notifications; Expo and Google deliver them. Purpose App functionality; not shared beyond service providers.
  - Camera: for QR pairing the image is processed on the phone and not collected. A picture taken for an agent is below.
- Data encrypted in transit: **yes**. Relay, Tailscale and HTTPS addresses always were; a plain LAN address (`mewla --lan`) is reached over TLS pinned to the computer's transport key, the pairing included (docs/architecture.md, "A plain LAN or Tailscale address"). What can still be plain: a computer with a Mewla older than 0.4.27 that is not on a relay, a person's own `http://` proxy that takes no TLS, and an address whose key is not proved yet while someone on that network breaks TLS. Users can request deletion: uninstalling deletes on-device data; turning counts off deletes unsent counts. No account in the app.
- Friends (Labs, off by default) shows a handle and posts to other Friends users: user-generated content: the content-rating questionnaire must say users can interact/share content. Play's UGC policy wants in-app report and block: blocking exists in Friends; verify "report" before production.

### The phone's data (Extensions, Phone)
Google's words (https://support.google.com/googleplay/android-developer/answer/10787469, read 2026-12-29): "Collect" means transmitting data from the app off the person's device, whether to the developer or anyone else. Data only sender and recipient can read is excepted; Mewla does not use that exception, since the person's model provider reads the answers afterwards. So each of these is **collected**, **optional** (off until the person connects the kind), purpose **App functionality** alone. **Shared: no**, on Google's exception for "a prominent in-app disclosure and consent": the kind's sheet says before Android's question that answers go through the model of the person's agent. **Processed ephemerally: no**: answers stay in the chat's history on the person's computer.

| Play's data type | From |
| --- | --- |
| Location: approximate location, precise location | Location, only while Mewla is open |
| Contacts | Contacts |
| Calendar events | Calendar |
| Messages: emails, SMS or MMS, other in-app messages | Notifications: what mail, SMS and chat apps put in theirs. The app reads no mailbox and no SMS store. |
| Photos and videos: photos | Camera, a picture the person takes |
| Audio files: voice or sound recordings, music files, other audio files | Microphone, Audio |
| App activity: installed apps, other actions | App use, Notifications, Now playing |

Alarms, Do Not Disturb and Calls send no data type of Play's. Deletion: Disconnect, and deleting the chat; both are the person's own to do.

### SDK-collected data to declare (Google's own disclosures, read 2026-12-07)
- ML Kit barcode scanning (bundled; https://developers.google.com/ml-kit/android-data-disclosure): device info (manufacturer, model, OS), app info (package name, versions), per-installation identifiers, performance metrics, error codes. Purpose: diagnostics and analytics (Google). Encrypted in transit; not given to third parties.
- Firebase Cloud Messaging + Installations (https://firebase.google.com/docs/android/play-data-disclosure): app version, Firebase user agent (device OS/model/brand), Firebase installation ID. Purpose: delivering messages, and Google's service measurement. Encrypted in transit; no third-party transfer except sub-processors.
Map to Play categories: Device or other IDs (install IDs, random app id, push token); App info and performance > Diagnostics (ML Kit performance/error codes) and Device info; all "collected", none "shared" (Google acts as service provider), encrypted in transit; purposes App functionality, Analytics. Camera and notifications are permissions, not data types.
