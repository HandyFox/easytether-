#!/bin/bash
# Builds ReflectTether.apk using only Debian/Ubuntu packages:
#   sudo apt install aapt apksigner zipalign dalvik-exchange libandroid-23-java android-framework-res openjdk-17-jdk-headless
# Set KEYSTORE and KEYSTORE_PASS to sign with your own key (alias "reflecttether").
# Otherwise a throwaway key is made, and updating means reinstalling.
set -euo pipefail
cd "$(dirname "$0")"
VERSION=${VERSION:-1.0.0}
CODE=${CODE:-1}
OUT=build; rm -rf $OUT; mkdir -p $OUT/gen $OUT/classes
SDK=/usr/lib/android-sdk/platforms/android-23/android.jar
JAVAC=${JAVAC:-$(ls /usr/lib/jvm/java-17-openjdk-*/bin/javac | head -1)}
aapt package -f -m -J $OUT/gen -S res -M AndroidManifest.xml -I /usr/share/android-framework-res/framework-res.apk \
  --min-sdk-version 21 --target-sdk-version 28 --version-code "$CODE" --version-name "$VERSION" -F $OUT/base.apk
"$JAVAC" -nowarn -Xlint:-options -source 8 -target 8 -bootclasspath $SDK -d $OUT/classes $(find src $OUT/gen -name '*.java')
dalvik-exchange --dex --min-sdk-version=21 --output=$OUT/classes.dex $OUT/classes
(cd $OUT && aapt add base.apk classes.dex >/dev/null)
zipalign -f 4 $OUT/base.apk $OUT/aligned.apk
if [ -z "${KEYSTORE:-}" ]; then
  KEYSTORE=$OUT/throwaway.jks KEYSTORE_PASS=throwaway
  keytool -genkeypair -keystore $KEYSTORE -storepass $KEYSTORE_PASS -alias reflecttether -keyalg RSA -keysize 2048 -validity 10000 -dname CN=ReflectTether 2>/dev/null
fi
export KEYSTORE_PASS
apksigner sign --ks "$KEYSTORE" --ks-pass env:KEYSTORE_PASS --ks-key-alias reflecttether --min-sdk-version 21 --out $OUT/ReflectTether.apk $OUT/aligned.apk
apksigner verify --min-sdk-version 21 $OUT/ReflectTether.apk
echo "Built $OUT/ReflectTether.apk"
