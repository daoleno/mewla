import groovy.json.JsonSlurper
import javax.inject.Inject

plugins { id("com.android.application") }

// One version for every client and the daemon: client/ui/nsh.json (X.Y.Z or X.Y.Z-beta.N). The version
// code follows from it by the rule in scripts/lib/release_identity.py, which the release checks the APK
// against: X·1 000 000 + Y·10 000 + Z·100 + (N for beta.N, 99 for a release). It only ever grows, and
// starts above the Expo app's (142 at 0.3.1) that this one replaces in place.
val uiDir = rootProject.file("../ui")
@Suppress("UNCHECKED_CAST")
val manifest = JsonSlurper().parse(uiDir.resolve("nsh.json")) as Map<String, Any>
val version = manifest["version"] as String
val versionParts = Regex("""(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-beta\.([1-9]\d*))?""").matchEntire(version)
  ?: throw GradleException("client/ui/nsh.json version must be X.Y.Z or X.Y.Z-beta.N, not $version")
val (major, minor, patch) = versionParts.groupValues.subList(1, 4).map { it.toInt() }
val beta = versionParts.groupValues[4].takeIf { it.isNotEmpty() }?.toInt()
if (minor > 99 || patch > 99 || (beta ?: 0) > 98) throw GradleException("$version has no version code (minor, patch ≤ 99, beta ≤ 98)")
val mewlaVersionCode = major * 1_000_000 + minor * 10_000 + patch * 100 + (beta ?: 99)
val devServer = providers.gradleProperty("mewla.devServer").orElse("").get().trim().also {
  if (it.isNotEmpty() && !Regex("""^wss?://[A-Za-z0-9.\-]+:\d+(/[A-Za-z0-9._\-/]*(\?token=[0-9a-f]+)?)?$""").matches(it))
    throw GradleException("mewla.devServer must be ws://<host>:<port>/ws, with ?token=<the server's> for another machine's, not $it")
}
val nshHome = providers.environmentVariable("NSH_HOME").orElse("${System.getProperty("user.home")}/.nsh").get()
val nshCli = providers.environmentVariable("NSH").orElse("$nshHome/bin/nsh").get()
// The release keystore is the one the Expo app is signed with (CI secrets only); without it, debug.
val releaseKeystore = providers.environmentVariable("MEWLA_ANDROID_KEYSTORE").orNull?.takeIf { it.isNotBlank() }
// Where the APK goes: "github" (the sideloaded APK: Phone use, self-update) or "play" (the store build: neither, and only the
// kinds of the phone's data that need no approval of Google's: phonedata/build.gradle.kts).
// The Expo app chose this with MEWLA_ANDROID_DISTRIBUTION; -Pmewla.channel=play builds the store variant.
val channel = providers.gradleProperty("mewla.channel").orNull ?: "github"
if (channel !in setOf("github", "play")) throw GradleException("mewla.channel must be github or play, not $channel")
// A proof's own release channel for the in-app update: -Pmewla.updateChannel=<releases URL>|<Ed25519 public key, PKIX base64>,
// e.g. http://127.0.0.1:8766/releases (the phone reaches the host through `adb reverse`). The app then reads that
// channel's signed manifest with that key instead of GitHub's, and may fetch it over loopback HTTP. Never with the
// release key: a build carrying a test key must not be the release.
val updateChannel = providers.gradleProperty("mewla.updateChannel").orElse("").get().trim().also {
  if (it.isEmpty()) return@also
  if (!Regex("""^(https://[A-Za-z0-9.\-]+|http://127\.0\.0\.1:\d+)(/[A-Za-z0-9._\-/]*)?\|[A-Za-z0-9+/=]{40,80}$""").matches(it))
    throw GradleException("mewla.updateChannel must be <https URL or http://127.0.0.1:port/...>|<PKIX base64 key>, not $it")
  if (releaseKeystore != null) throw GradleException("mewla.updateChannel is for proof builds: not with the release keystore")
  if (channel != "github") throw GradleException("mewla.updateChannel goes with the GitHub channel")
}

// OTA updates (docs/ci-release.md#ota-updates): a release build carries assets/nsh/assets/nsh-updater.json, which NSH's
// launcher (MainActivity → OtaLaunch) reads: the feed for this build's native key, the manifest key and the package
// roots (scripts/lib/ota.py config android). Debug builds carry none, so they run their own code. A proof gives its own
// file (its own feed, e.g. http://127.0.0.1:<port>/latest.json through `adb reverse`, and its test keys):
// -Pmewla.otaConfig=<nsh-updater.json>. Never with the release key: a build trusting a test key must not be the release.
val otaConfigFile = providers.gradleProperty("mewla.otaConfig").orNull?.takeIf { it.isNotBlank() }?.let { file(it) }?.also {
  if (!it.isFile) throw GradleException("mewla.otaConfig: no such file $it")
  if (releaseKeystore != null) throw GradleException("mewla.otaConfig is for proof builds: not with the release keystore")
}

// A proof's Play: -Pmewla.playUpdateFake=true plays Google Play's side of the in-app update with Google's own
// FakeAppUpdateManager (src/play/.../PlayUpdateProof.kt), for the lane phone, which has no Play Store account.
// Never with the release key: a build that fakes Play must not be the release.
val playUpdateFake = providers.gradleProperty("mewla.playUpdateFake").orNull == "true"
if (playUpdateFake) {
  if (releaseKeystore != null) throw GradleException("mewla.playUpdateFake is for proof builds: not with the release keystore")
  if (channel != "play") throw GradleException("mewla.playUpdateFake goes with the Play channel")
}

// The terminal's libghostty-vt: built once per ABI by scripts/build-libghostty.sh into native/terminal-vt
// (libs/android/<abi> and include/ghostty, the daemon's engine shares its lock). -Pmewla.ghostty=<dir> points elsewhere.
val ghostty = file(providers.gradleProperty("mewla.ghostty").orNull ?: "${rootDir}/../../native/terminal-vt")
val abis = (providers.gradleProperty("mewla.abis").orNull ?: "arm64-v8a,x86_64").split(",")
for (abi in abis) {
  val so = ghostty.resolve("libs/android/$abi/libghostty_vt.so")
  if (!so.exists()) throw GradleException("libghostty-vt for $abi is missing ($so). Build it: ./scripts/build-libghostty.sh --abis $abi, or pass -Pmewla.abis / -Pmewla.ghostty.")
}

android {
  namespace = "com.daoleno.mewla"
  compileSdk = 36
  defaultConfig {
    applicationId = "ai.mewla"
    minSdk = 28
    targetSdk = 36
    versionCode = mewlaVersionCode
    versionName = version
    // -Pmewla.abis=arm64-v8a for a phone-only build (half the size).
    ndk { abiFilters += abis }
    externalNativeBuild { cmake { arguments += "-DMEWLA_GHOSTTY=${ghostty.absolutePath}" } }
    buildConfigField("String", "CHANNEL", "\"$channel\"")
    buildConfigField("String", "UPDATE_CHANNEL", "\"$updateChannel\"")
    manifestPlaceholders["mewlaUpdateLoopback"] = if (updateChannel.startsWith("http://127.0.0.1:")) "true" else "false"
  }
  flavorDimensions += "identity"
  productFlavors {
    create("production") { dimension = "identity"; resValue("string", "app_name", "Mewla") }
    // Installs beside the store app: the preview builds of the NSH client.
    create("preview") { dimension = "identity"; applicationIdSuffix = ".preview"; resValue("string", "app_name", "Mewla Preview") }
  }
  signingConfigs {
    if (releaseKeystore != null) create("release") {
      storeFile = file(releaseKeystore)
      storePassword = System.getenv("MEWLA_ANDROID_KEYSTORE_PASSWORD")
      keyAlias = System.getenv("MEWLA_ANDROID_KEY_ALIAS")
      keyPassword = System.getenv("MEWLA_ANDROID_KEY_PASSWORD")
    }
  }
  buildTypes {
    // The dev build (hot reload) sits beside the Preview under its own name.
    // -Pmewla.devServer=ws://<host>:<port>/ws: the `nsh dev` server the Dev app opens on (client/scripts/dev-android.sh
    // passes the building host's), so no address is in the source; release builds have no such field.
    getByName("debug") {
      applicationIdSuffix = ".debug"
      resValue("string", "app_name", "Mewla Dev")
      buildConfigField("String", "DEV_SERVER", "\"$devServer\"")
    }
    getByName("release") {
      signingConfig = signingConfigs.findByName("release") ?: signingConfigs.getByName("debug")
      isMinifyEnabled = true
      isShrinkResources = true
      proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"), "proguard-rules.pro")
    }
  }
  buildFeatures { buildConfig = true; resValues = true }
  packaging { jniLibs { useLegacyPackaging = true } }
  testOptions { unitTests.isReturnDefaultValues = true }
  externalNativeBuild { cmake { path = file("CMakeLists.txt"); version = "3.22.1" } }
  ndkVersion = "27.1.12297006"
  sourceSets {
    getByName("main") {
      jniLibs.directories.add(ghostty.resolve("libs/android").path)
      // The terminal's font (client/native/terminal/fonts, scripts/subset-terminal-font.py), shared with iOS and the web.
      assets.directories.add("${rootDir}/../native/terminal/fonts")
      // ChannelHosts: what this channel adds to the app (src/github or src/play).
      java.directories.add("src/$channel/java")
      kotlin.directories.add("src/$channel/java")
      // The Play build's proof (-Pmewla.playUpdateFake) is compiled only when asked for: the release has no fake Play in it.
      if (channel == "play") {
        val proof = if (playUpdateFake) "src/playProof/java" else "src/playStock/java"
        java.directories.add(proof)
        kotlin.directories.add(proof)
      }
    }
    // Channel manifest overlay (src/github or src/play) merges over src/main for every flavor.
    for (flavor in listOf("production", "preview")) {
      getByName(flavor).manifest.srcFile("src/$channel/AndroidManifest.xml")
    }
  }
}

// The app itself: client/ui (and the core it imports) bundled and compiled to bytecode, as assets/nsh.
abstract class BundleUi : DefaultTask() {
  @get:InputDirectory @get:PathSensitive(PathSensitivity.RELATIVE) abstract val ui: DirectoryProperty
  @get:InputDirectory @get:PathSensitive(PathSensitivity.RELATIVE) abstract val core: DirectoryProperty
  @get:Input abstract val nsh: Property<String>
  @get:OutputDirectory abstract val assets: DirectoryProperty
  @get:Inject abstract val exec: ExecOperations

  @TaskAction fun bundle() {
    val out = assets.get().asFile.resolve("nsh")
    out.deleteRecursively()
    exec.exec { commandLine(nsh.get(), "build", "--release", "-o", out.path, ui.get().asFile.path) }
    // The source map is for `nsh symbolicate`, not for the phone.
    out.resolve("bundle.js.map").let { it.copyTo(assets.get().asFile.resolveSibling("bundleUi.js.map"), overwrite = true); it.delete() }
  }
}
val bundleUi = tasks.register<BundleUi>("bundleUi") {
  ui.set(uiDir)
  core.set(rootProject.file("../core"))
  nsh.set(nshCli)
}
// The OTA configuration of a release build (otaConfigFile above): written fresh on every build, since the native key
// is a hash of files Gradle does not track as this task's inputs.
abstract class OtaConfig : DefaultTask() {
  @get:Input abstract val script: Property<String>
  @get:Input @get:Optional abstract val proof: Property<String>
  @get:OutputDirectory abstract val assets: DirectoryProperty
  @get:Inject abstract val exec: ExecOperations

  @TaskAction fun write() {
    val out = assets.get().asFile.resolve("nsh/assets/nsh-updater.json")
    out.parentFile.mkdirs()
    val given = proof.orNull
    if (given != null) File(given).copyTo(out, overwrite = true)
    else exec.exec { commandLine("python3", script.get(), "config", "android", "--out", out.path) }
  }
}

// The Ghostty MIT notice (the text Settings > Open-source licenses shows), also as assets/notices/GHOSTTY-MIT.txt:
// where the Expo APK had it, and what scripts/verify-apk-notice.sh checks in the release APK and Play bundle.
abstract class GhosttyNotice : DefaultTask() {
  @get:InputFile @get:PathSensitive(PathSensitivity.NONE) abstract val notice: RegularFileProperty
  @get:OutputDirectory abstract val assets: DirectoryProperty

  @TaskAction fun copy() {
    val out = assets.get().asFile.resolve("notices")
    out.deleteRecursively()
    out.mkdirs()
    notice.get().asFile.copyTo(out.resolve("GHOSTTY-MIT.txt"))
  }
}
val ghosttyNotice = tasks.register<GhosttyNotice>("ghosttyNotice") {
  notice.set(uiDir.resolve("more/settings/licenses/texts/Ghostty-MIT.txt"))
}
// Push: Firebase reads its app entry from resources (what the google-services plugin writes). The plugin
// fails every variant whose package has no entry in the file, so the entry is looked up here instead and a
// variant without one (the preview identity, until Firebase lists it) builds without push. A production
// release without its entry would ship without push and say nothing, so checkProductionReleasePush fails it.
val googleServices = file("google-services.json")
@Suppress("UNCHECKED_CAST")
fun firebaseEntry(packageName: String): Map<String, String>? {
  if (!googleServices.isFile) return null
  val json = JsonSlurper().parse(googleServices) as Map<String, Any>
  val project = json["project_info"] as Map<String, Any>
  val client = (json["client"] as List<Map<String, Any>>).firstOrNull {
    ((it["client_info"] as Map<String, Any>)["android_client_info"] as Map<String, Any>)["package_name"] == packageName
  } ?: return null
  val apiKey = (client["api_key"] as List<Map<String, Any>>).first()["current_key"] as String
  return mapOf(
    "google_app_id" to ((client["client_info"] as Map<String, Any>)["mobilesdk_app_id"] as String),
    "gcm_defaultSenderId" to (project["project_number"] as String),
    "google_api_key" to apiKey,
    "google_crash_reporting_api_key" to apiKey,
    "project_id" to (project["project_id"] as String),
    "google_storage_bucket" to ((project["storage_bucket"] as? String) ?: ""),
  )
}

// After R8: every component registrar the manifest names (Firebase, ML Kit) must still have the no-arg
// constructor they are built with by reflection, or that component is silently missing at run time
// (a release-only crash: proguard-rules.pro). Reads R8's seeds, so it costs nothing to run on every build.
tasks.matching { it.name.startsWith("minify") && it.name.endsWith("WithR8") }.configureEach {
  val variant = name.removePrefix("minify").removeSuffix("WithR8").replaceFirstChar { it.lowercase() }
  val build = layout.buildDirectory
  doLast {
    val seeds = build.file("outputs/mapping/$variant/seeds.txt").get().asFile
    val manifest = build.dir("intermediates/merged_manifests/$variant").get().asFile.walk().firstOrNull { it.name == "AndroidManifest.xml" }
      ?: throw GradleException("verifyRegistrars: no merged manifest for $variant")
    val registrars = Regex("""android:name="com\.google\.firebase\.components:([\w.$]+)"""").findAll(manifest.readText()).map { it.groupValues[1] }.toList()
    val kept = seeds.readLines().toSet()
    val missing = registrars.filter { "$it: ${it.substringAfterLast('.')}()" !in kept }
    if (missing.isNotEmpty()) throw GradleException("verifyRegistrars: R8 removed the constructor of ${missing.joinToString()}; see proguard-rules.pro")
    logger.lifecycle("verifyRegistrars: ${registrars.size} component registrars keep their constructors ($variant)")
  }
}

androidComponents {
  onVariants { variant ->
    variant.sources.assets?.addGeneratedSourceDirectory(bundleUi, BundleUi::assets)
    variant.sources.assets?.addGeneratedSourceDirectory(ghosttyNotice, GhosttyNotice::assets)
    if (variant.buildType == "release") {
      val ota = tasks.register<OtaConfig>("otaConfig${variant.name.replaceFirstChar { it.uppercase() }}") {
        script.set(rootProject.file("../../scripts/lib/ota.py").path)
        otaConfigFile?.let { proof.set(it.path) }
        outputs.upToDateWhen { false }
      }
      variant.sources.assets?.addGeneratedSourceDirectory(ota, OtaConfig::assets)
    }
    val firebase = firebaseEntry(variant.applicationId.get())
    firebase?.forEach { (name, value) ->
      variant.resValues.put(variant.makeResValueKey("string", name), com.android.build.api.variant.ResValue(value, null))
    }
    if (variant.flavorName == "production" && variant.buildType == "release") {
      val variantName = variant.name.replaceFirstChar { it.uppercase() }
      val hasPush = firebase != null
      val missing = "${googleServices.path} has no Firebase entry for ${variant.applicationId.get()}: the $variantName build would have no push"
      val check = tasks.register("check${variantName}Push") { doLast { if (!hasPush) throw GradleException(missing) } }
      tasks.matching { it.name == "pre${variantName}Build" }.configureEach { dependsOn(check) }
    }
  }
}

dependencies {
  debugImplementation(files("$nshHome/embed/android/nsh-dev.aar"))
  releaseImplementation(files("$nshHome/embed/android/nsh.aar"))
  implementation("androidx.activity:activity:1.8.2")
  implementation("androidx.browser:browser:1.9.0")
  implementation("androidx.core:core-ktx:1.17.0")
  implementation("androidx.camera:camera-camera2:1.6.0")
  implementation("androidx.camera:camera-lifecycle:1.6.0")
  implementation("androidx.camera:camera-view:1.6.0")
  implementation("com.google.mlkit:barcode-scanning:17.3.0")
  implementation("com.google.firebase:firebase-messaging:25.0.1")
  implementation("androidx.lifecycle:lifecycle-common:2.9.4")
  implementation(project(":phonelink"))
  implementation(project(":phonedata"))
  if (channel == "github") {
    implementation(project(":phone"))
    implementation(project(":appupdate"))
  }
  // Play's In-App Updates (the Play build's update.*, src/play/.../update/UpdateHost.kt): Play downloads, the person restarts.
  if (channel == "play") implementation("com.google.android.play:app-update:2.1.0")
  testImplementation("junit:junit:4.13.2")
  testImplementation("org.json:json:20240303")
}
