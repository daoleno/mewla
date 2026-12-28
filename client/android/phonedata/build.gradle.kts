plugins { id("com.android.library") }

// The phone's data for the current computer (Extensions > Phone): what the person connected here, kind by kind, read
// when the computer asks. Health first. GitHub APK only: the Play build never links it, so its manifest carries none
// of these permissions until Google has approved them (docs/extensions.md#phone).
android {
  namespace = "com.daoleno.mewla.phonedata"
  compileSdk = 36
  defaultConfig { minSdk = 28 }
  testOptions { unitTests.isReturnDefaultValues = true }
}

dependencies {
  // The signed link to the computer (phone/link).
  implementation(project(":phone"))
  implementation("androidx.activity:activity:1.8.2")
  implementation("androidx.core:core-ktx:1.17.0")
  implementation("androidx.health.connect:connect-client:1.1.0")
  implementation("org.jetbrains.kotlinx:kotlinx-coroutines-android:1.10.2")
  testImplementation("junit:junit:4.13.2")
  testImplementation("org.json:json:20240303")
}
