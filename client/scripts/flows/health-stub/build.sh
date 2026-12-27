#!/usr/bin/env bash
# build.sh OUT.apk: the stand-in band app of flows/phone-data.sh, without Gradle (framework API only). It writes invented
# records into Health Connect. For the emulator only: it takes the name of Xiaomi's app to stand where that app would.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
sdk="${ANDROID_HOME:-$HOME/Android/Sdk}"; tools="$(ls -d "$sdk"/build-tools/* | sort -V | tail -1)"; jar="$sdk/platforms/android-36/android.jar"
java="${JAVA_HOME:-/usr/lib/jvm/java-17-openjdk}/bin"
w="$(mktemp -d "${TMPDIR:-/tmp}/health-stub.XXXXXX")"
mkdir "$w/classes" "$w/dex"
"$tools/aapt2" link -I "$jar" --manifest "$here/AndroidManifest.xml" -o "$w/a.apk"
"$java/javac" -nowarn -Xlint:-options --release 17 -cp "$jar" -d "$w/classes" "$here"/*.java
find "$w/classes" -name '*.class' -exec "$tools/d8" --release --min-api 34 --lib "$jar" --output "$w/dex" {} +
python3 -I -c 'import sys,zipfile; zipfile.ZipFile(sys.argv[1],"a",zipfile.ZIP_DEFLATED).write(sys.argv[2],"classes.dex")' "$w/a.apk" "$w/dex/classes.dex"
"$tools/zipalign" -f 4 "$w/a.apk" "$w/b.apk"
"$java/keytool" -genkeypair -keystore "$w/key.p12" -storetype PKCS12 -storepass throwaway -alias stub -keyalg RSA -dname CN=stub -validity 30 2> /dev/null
"$tools/apksigner" sign --ks "$w/key.p12" --ks-pass pass:throwaway --out "$1" "$w/b.apk" 2> /dev/null
