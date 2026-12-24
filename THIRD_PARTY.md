# Other people's work in ReflectTether

| Part | Used for | License |
|---|---|---|
| [gVisor](https://gvisor.dev) network stack | Turning packets into connections | Apache 2.0, `pc/vendor/gvisor.dev/gvisor/LICENSE` |
| [google/btree](https://github.com/google/btree) | Used by gVisor | Apache 2.0, in `pc/vendor` |
| Go `x/sys` and `x/time` | Used by gVisor | BSD 3-Clause, in `pc/vendor` |
| [Wintun](https://www.wintun.net) | Windows network adapter; downloaded at build time, unmodified | Prebuilt Binaries License, installed beside it |
| [adb](https://developer.android.com/tools/adb) | USB on Windows; downloaded at build time, unmodified | Apache 2.0, `NOTICE.txt` installed beside it |

The library copies in `pc/vendor` come from Ubuntu 24.04's source packages.
