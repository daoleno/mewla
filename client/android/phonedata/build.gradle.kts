plugins { id("com.android.library") }

// The phone's data for the current computer (Extensions > Phone): what the person connected here, kind by kind, read
// when the computer asks. src/main has the kinds every channel has. src/github has those Google Play wants to approve
// first (health, photos) or that are not asked for there (files), and src/messages SMS and the call log: their code,
// permissions and components are not in the Play build at all. One that is approved moves to src/main, and into PLAY_KINDS of
// scripts/verify-aab-play.py (docs/ci-release.md#google-play).
val channel = providers.gradleProperty("mewla.channel").orNull ?: "github"
// SMS and the call log in a Play build, while Mewla is the default assistant: for showing Google, never for a release
// before Google approved them (scripts/verify-aab-play.py refuses the bundle).
val messages = providers.gradleProperty("mewla.messages").orNull == "true"
val kinds = when {
  channel == "github" -> listOf("github", "messages")
  messages -> listOf("playMessages", "messages")
  else -> listOf(channel)
}

android {
  namespace = "com.daoleno.mewla.phonedata"
  compileSdk = 36
  defaultConfig { minSdk = 28 }
  testOptions { unitTests.isReturnDefaultValues = true }
  sourceSets {
    getByName("main") {
      for (dir in kinds) {
        java.directories.add("src/$dir/java")
        kotlin.directories.add("src/$dir/java")
      }
    }
    if (channel == "github") {
      getByName("test") {
        java.directories.add("src/githubTest/java")
        kotlin.directories.add("src/githubTest/java")
      }
    }
    // Merges over src/main for every build type.
    if (kinds.size > 1) for (type in listOf("debug", "release")) getByName(type).manifest.srcFile("src/${kinds.first()}/AndroidManifest.xml")
  }
}

dependencies {
  // The signed link to the computer.
  implementation(project(":phonelink"))
  implementation("androidx.activity:activity:1.8.2")
  implementation("androidx.core:core-ktx:1.17.0")
  if (channel == "github") implementation("androidx.health.connect:connect-client:1.1.0")
  implementation("org.jetbrains.kotlinx:kotlinx-coroutines-android:1.10.2")
  testImplementation("junit:junit:4.13.2")
  testImplementation("org.json:json:20240303")
}
