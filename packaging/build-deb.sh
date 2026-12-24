#!/bin/bash
# Usage: build-deb.sh path/to/ReflectTether.apk outdir   (needs Go 1.22 or newer)
set -euo pipefail
APK=$(readlink -f "$1"); mkdir -p "$2"; OUT=$(readlink -f "$2"); HERE=$(cd "$(dirname "$0")" && pwd)
VERSION=${VERSION:-1.0.0}; R=$(mktemp -d); trap 'rm -rf "$R"' EXIT; chmod 755 "$R"
mkdir -p "$R"/DEBIAN "$R"/usr/bin "$R"/usr/share/{applications,reflecttether,polkit-1/actions,icons/hicolor/256x256/apps,doc/reflecttether}
(cd "$HERE/../pc" && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -mod=vendor -trimpath -ldflags "-s -w -X main.version=$VERSION" -o "$R/usr/bin/reflecttether" .)
install -m644 "$APK" "$R/usr/share/reflecttether/ReflectTether.apk"
install -m644 "$HERE/reflecttether.desktop" "$R/usr/share/applications/"
install -m644 "$HERE/com.reflecttether.policy" "$R/usr/share/polkit-1/actions/"
install -m644 "$HERE/reflecttether.png" "$R/usr/share/icons/hicolor/256x256/apps/"
install -m644 "$HERE/../THIRD_PARTY.md" "$R/usr/share/doc/reflecttether/"
cat > "$R/DEBIAN/control" <<C
Package: reflecttether
Version: $VERSION
Architecture: amd64
Maintainer: HandyFox <HandyFox@users.noreply.github.com>
Depends: adb, iproute2, network-manager, pkexec | policykit-1, xdg-utils
Recommends: zenity
Section: net
Priority: optional
Homepage: https://github.com/HandyFox/easytether-
Description: Use your phone's mobile data on this computer
 Connects to the ReflectTether phone app over Wi-Fi Direct, or USB when Wi-Fi
 is not available, and gives every program on the computer internet access.
C
cat > "$R/DEBIAN/prerm" <<'C'
#!/bin/sh
pkill -TERM -f '^/usr/bin/reflecttether engine' || true
C
cat > "$R/DEBIAN/postrm" <<'C'
#!/bin/sh
if [ "$1" = purge ]; then
  rm -rf /var/lib/reflecttether /etc/NetworkManager/system-connections/ReflectTether.nmconnection
fi
C
chmod 755 "$R/DEBIAN/prerm" "$R/DEBIAN/postrm"
dpkg-deb --root-owner-group -b "$R" "$OUT/reflecttether_${VERSION}_amd64.deb"
