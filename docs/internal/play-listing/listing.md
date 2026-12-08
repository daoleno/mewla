# Play listing (en-US), from mewla.ai

App name: Mewla
Default language: English (United States). App, Free.
Category: Productivity. Contact: support@mewla.ai. Website: https://mewla.ai
Privacy policy: https://mewla.ai/privacy/  (exists, last updated 30 Nov 2026)

Short description (80 max):
Naps all day. Ships all night. Run your AI agents from your phone.

Full description:
Naps all day. Ships all night.

Mewla is the app for your agents. Install Mewla on your own computer (macOS, Linux or Windows), pair this app once by scanning a QR code, and run Claude Code, Codex and other agents from your phone.

Tell Brain the goal. It plans the work, runs agents side by side on your computer, reviews what they made, and calls you only when it matters.

• Brain leads the team: say what you want done; Workers do it on your computer.
• Your agents, your models: Claude Code, Codex, Grok, Pi and OpenCode on the models you choose, including your own gateway or a local model.
• It keeps going while you are away: book Work for later, or have Brain watch a build, a page or a feed.
• It calls you only when it matters: a question or an approval, answered once, from the lock screen or in chat.
• Find anything: every hit lit in its chat, stepped through or listed by day.
• Hands on every computer: watch Screen and Chrome from your phone, or take over.
• Reports open as pages; share a photo, file or link to Mewla from any app.

Your work stays between your phone and your own computer. No account in the app, no ads, no tracking.

Mewla needs the free Mewla program on a computer you own: https://mewla.ai

Graphics (this folder): icon-512.png; feature-1024x500.png; phone-1..8 (1080x1920, "Night Shift": night sky, a two-line headline, a Pixel 6 around a raw screenshot of the Android app, dark mode, invented "workbench" fixtures): plan, tray, lock (the lock-screen question), session, find-list, computers, calendar, providers. Regenerate with store-art/render.sh; store-art/capture.sh retakes the screenshots on the lane phone (capture-tablet.sh the tablet ones). Tablets (16:9, 1920x1080, one-line headline, a landscape tablet around raw captures of the app's wide layout, tray beside the page): tablet7-1..7 (7": plan, tray, session, find-list, computers, calendar, providers; captured at 960x540 dp) and tablet10-1..6 (10": the same without providers, whose detail pane clips the provider's name; captured at 1280x720 dp). No lock-screen frame (a lock screen is not the app's layout). Captures: store-art/captures/tablet7 and tablet10, taken on the lane phone with `wm size 1080x1920`, landscape rotation and density 320 / 240.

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
