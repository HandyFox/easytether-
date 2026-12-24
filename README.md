# ReflectTether

Use your Android phone's mobile data on a Windows or Linux Mint computer, without the phone's built-in hotspot. It works on keypad phones such as the Sonim XP5900 and Kyocera E4810 as well as touchscreen phones, and needs no root.

ReflectTether connects over **Wi-Fi Direct first and falls back to USB**. Every program on the computer goes online, not only the browser.

## Install

Open the latest successful run on the [Actions page](https://github.com/HandyFox/easytether-/actions) while signed in to GitHub, and download from **Artifacts**:

| File | For |
|---|---|
| `ReflectTether-Windows` | Windows 10 or 11, 64-bit. Windows warns that the publisher is unknown, because the installer is not signed. |
| `ReflectTether-Linux-Mint` | Mint 21 or newer. Install with `sudo apt install ./reflecttether_*.deb` |
| `ReflectTether-phone` | Android 5 or newer. The computer apps already include a copy. |

### Putting the app on the phone

**With USB debugging:** plug the phone in, open ReflectTether on the computer, and choose **Set up a phone**, then **Install the phone app over USB**. This also grants the app's location permission.

**Without USB debugging:** copy the APK to the phone or a memory card, open it in the phone's file manager and allow installing from that source. If the phone blocks installing apps altogether, ReflectTether cannot be used on it.

To turn on USB debugging: Settings > About phone, press OK on **Build number** seven times, then Settings > System > Developer options > USB debugging. Menus differ between phones.

## Use

1. Open ReflectTether on the phone. Sharing starts by itself.
2. Open ReflectTether on the computer and choose **Connect**.

The first time, either have the phone plugged in with USB debugging on, and the Wi-Fi details are copied for you, or type the network name and password from the phone's screen.

On a keypad phone, the arrows move and OK selects. Sharing continues with the phone closed, until you press **Stop**.

## Good to know

- Mobile data used by the computer counts against your plan. Your carrier may still recognise it as tethering, and some plans do not allow it.
- While the computer is on Wi-Fi Direct, its Wi-Fi is not connected to other networks.
- If the phone itself is on Wi-Fi, it shares that Wi-Fi. Disconnect it to share mobile data.
- Some computers' Wi-Fi or some phones refuse Wi-Fi Direct. USB covers those, but needs USB debugging.
- IPv6 is not carried. Ordinary websites work without it. `ping` does not work.
- Android versions before 10 choose the network name and password themselves and may change them. Connect once over USB, or type the new ones.
- A device without the computer app can join the phone's network and use the manual proxy `192.168.49.1`, port `8228`.

## How it works

```
programs -> virtual network adapter -> ReflectTether on the computer
         -> Wi-Fi Direct or USB -> ReflectTether on the phone -> mobile data
```

The computer app turns network packets into connection requests, and the phone app opens those connections as an ordinary app. The phone serves only networks that it hosts itself, and hands out its Wi-Fi password only over USB.

| Folder | Contents |
|---|---|
| `android/` | Phone app (Java, no libraries). `android/build.sh` builds it on Ubuntu or Mint. |
| `pc/` | Windows and Linux app (Go). All libraries are in `pc/vendor`. |
| `packaging/` | Installers and the end-to-end test |

## Signing the phone app

Builds are signed with a throwaway key unless you add your own, so a newer APK will not install over an older one by hand. The computer app handles this by reinstalling. To fix it for good, make a key once, keep it safe, and add it to the repository's Actions secrets as `KEYSTORE_BASE64` and `KEYSTORE_PASS`:

```
keytool -genkeypair -keystore key.jks -alias reflecttether -keyalg RSA -keysize 2048 -validity 10000
base64 -w0 key.jks
```

Pushing a tag such as `v1.0.0` publishes the files on the Releases page.

See [THIRD_PARTY.md](THIRD_PARTY.md) for the other software used.
