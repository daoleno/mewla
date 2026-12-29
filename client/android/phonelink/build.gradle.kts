plugins { id("com.android.library") }

// The signed WebSocket from this phone to its computer, with no screen of the app open: what Phone use (:phone) and
// the phone's data (:phonedata) both speak over. In every channel; it asks for nothing but the network.
android {
  namespace = "com.daoleno.mewla.phone.link"
  compileSdk = 36
  defaultConfig {
    minSdk = 28
    // The device key source is made by the class name in the manifest.
    consumerProguardFiles("consumer-rules.pro")
  }
  testOptions { unitTests.isReturnDefaultValues = true }
}

dependencies {
  implementation("com.squareup.okhttp3:okhttp:4.12.0")
  testImplementation("junit:junit:4.13.2")
  testImplementation("org.json:json:20240303")
}
