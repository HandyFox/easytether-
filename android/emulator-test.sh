#!/bin/bash
# Installs the app on a running emulator and loads a real web page through it over USB debugging.
set -eu
exec > >(tee emulator.log) 2>&1; set -x
report() {
  adb exec-out screencap -p > screen.png || true
  { tail -15 emulator.log; adb logcat -d -s ReflectTether AndroidRuntime:E | tail -25; } > why.log || true
  echo "::error title=emulator::$(sed 's/%/%25/g' why.log | sed ':a;N;$!ba;s/\n/%0A/g')"
}
trap report ERR
adb install -r -g "$1"
adb shell wm size 240x320; adb shell wm density 120
adb shell am start -n com.reflecttether/.MainActivity
P=$(adb forward tcp:0 localabstract:reflecttether)
for i in $(seq 30); do curl -s -m 5 -x socks5h://127.0.0.1:$P http://example.com/ | grep -q "Example Domain" && break; sleep 2; done
curl -sS -m 20 -x socks5h://127.0.0.1:$P https://example.com/ | grep "Example Domain"
curl -sS -m 20 -x http://127.0.0.1:$P https://example.com/ | grep "Example Domain"
adb exec-out screencap -p > screen.png
# The keypad alone must be able to stop and start sharing.
# Emulators have a touchscreen, so the first arrow press only switches Android to keypad mode.
adb shell input keyevent KEYCODE_DPAD_UP; sleep 1
adb shell input keyevent KEYCODE_DPAD_CENTER; sleep 4
if curl -s -m 5 -x socks5h://127.0.0.1:$P http://example.com/; then echo 'still sharing after Stop'; false; fi
adb shell input keyevent KEYCODE_DPAD_CENTER; sleep 6
curl -sS -m 20 -x socks5h://127.0.0.1:$P http://example.com/ | grep "Example Domain"
adb logcat -d -s ReflectTether AndroidRuntime:E
