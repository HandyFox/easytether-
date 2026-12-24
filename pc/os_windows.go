package main

import (
	"context"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const (
	tunName  = "ReflectTether"
	wifiName = "ReflectTether"
)

func exeDir() string           { p, _ := os.Executable(); return filepath.Dir(p) }
func stateDir() string         { return filepath.Join(os.Getenv("ProgramData"), "ReflectTether") }
func apkPath() string          { return filepath.Join(exeDir(), "ReflectTether.apk") }
func openURL(url string) error { return shellExecute("open", url, "") }

func system32(name string) string {
	return filepath.Join(os.Getenv("SystemRoot"), "System32", name)
}

// adbPath uses only the copy installed beside this program, never one found on PATH,
// because the engine runs as administrator.
func adbPath() string {
	p := filepath.Join(exeDir(), "adb", "adb.exe")
	if _, err := os.Stat(p); err != nil {
		return ""
	}
	return p
}

func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}

func run(timeout time.Duration, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, system32(name), args...)
	hideWindow(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		err = fmt.Errorf("%s %s: %s (%w)", name, strings.Join(args, " "), strings.TrimSpace(string(out)), err)
	}
	return string(out), err
}

func netsh(args ...string) (string, error) { return run(15*time.Second, "netsh.exe", args...) }

// ---- Virtual adapter, using the signed Wintun driver ----

func openTun() (tunDevice, func(), error) {
	dev, err := newWintun(tunName)
	if err != nil {
		return nil, nil, fmt.Errorf("Could not create the network adapter: %w", err)
	}
	steps := [][]string{
		{"interface", "ipv4", "set", "address", "name=" + tunName, "source=static", "address=198.18.0.1", "mask=255.255.255.252"},
		{"interface", "ipv4", "set", "subinterface", tunName, fmt.Sprint("mtu=", tunMTU), "store=active"},
		{"interface", "ipv4", "set", "interface", tunName, "metric=1", "store=active"},
		{"interface", "ipv4", "set", "dnsservers", "name=" + tunName, "source=static", "address=" + virtualDNS, "register=none", "validate=no"},
		// Two halves beat any existing default route without touching it.
		{"interface", "ipv4", "add", "route", "0.0.0.0/1", tunName, "metric=1", "store=active"},
		{"interface", "ipv4", "add", "route", "128.0.0.0/1", tunName, "metric=1", "store=active"},
	}
	for _, s := range steps {
		// Windows can take a moment to finish creating the adapter.
		for try := 0; ; try++ {
			if _, err = netsh(s...); err == nil || try == 5 {
				break
			}
			time.Sleep(500 * time.Millisecond)
		}
		if err != nil {
			dev.Close()
			return nil, nil, err
		}
	}
	run(5*time.Second, "ipconfig.exe", "/flushdns")
	// Addresses, routes and DNS all vanish with the adapter.
	return dev, func() {}, nil
}

func restoreDNS() {}

// ---- Wi-Fi Direct, joined like any other Wi-Fi network ----

func savePhoneWifi(ssid, pass string) error {
	esc := func(s string) string {
		var b strings.Builder
		xml.EscapeText(&b, []byte(s))
		return b.String()
	}
	text := `<?xml version="1.0"?>
<WLANProfile xmlns="http://www.microsoft.com/networking/WLAN/profile/v1">
<name>` + wifiName + `</name>
<SSIDConfig><SSID><hex>` + strings.ToUpper(hex.EncodeToString([]byte(ssid))) + `</hex><name>` + esc(ssid) + `</name></SSID></SSIDConfig>
<connectionType>ESS</connectionType>
<connectionMode>manual</connectionMode>
<MSM><security>
<authEncryption><authentication>WPA2PSK</authentication><encryption>AES</encryption><useOneX>false</useOneX></authEncryption>
<sharedKey><keyType>passPhrase</keyType><protected>false</protected><keyMaterial>` + esc(pass) + `</keyMaterial></sharedKey>
</security></MSM>
</WLANProfile>`
	f, err := os.CreateTemp("", "reflect*.xml")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	f.WriteString(text)
	f.Close()
	if _, err = netsh("wlan", "add", "profile", "filename="+f.Name(), "user=all"); err != nil {
		return errors.New("Windows could not save the phone's Wi-Fi details. Is Wi-Fi turned on?")
	}
	return nil
}

var (
	previousWifi string
	profileLine  = regexp.MustCompile(`(?m)^\s*Profile\s*:\s*(.+?)\s*$`)
)

func joinPhoneWifi(ctx context.Context, ssid string) error {
	if out, err := netsh("wlan", "show", "interfaces"); err == nil {
		if m := profileLine.FindStringSubmatch(out); m != nil && m[1] != wifiName {
			previousWifi = m[1]
		}
	}
	netsh("wlan", "show", "networks") // nudges Windows into a fresh scan
	var err error
	for try := 0; try < 4 && ctx.Err() == nil; try++ {
		if _, err = netsh("wlan", "connect", "name="+wifiName, "ssid="+ssid); err == nil {
			return nil
		}
		time.Sleep(2 * time.Second)
	}
	return err
}

func leavePhoneWifi() {
	out, err := netsh("wlan", "show", "interfaces")
	if err == nil {
		if m := profileLine.FindStringSubmatch(out); m == nil || m[1] != wifiName {
			if previousWifi == "" {
				return
			}
		} else {
			netsh("wlan", "disconnect")
		}
	}
	if previousWifi != "" {
		netsh("wlan", "connect", "name="+previousWifi)
		previousWifi = ""
	}
}

var ssidLine = regexp.MustCompile(`(?m)^SSID \d+\s*:\s*(.+?)\s*$`)

func scanWifi() []string {
	out, _ := netsh("wlan", "show", "networks")
	var names []string
	for _, m := range ssidLine.FindAllStringSubmatch(out, -1) {
		names = append(names, m[1])
	}
	return names
}

func gateways() []string {
	out, _ := run(5*time.Second, "route.exe", "print", "-4", "0.0.0.0")
	return privateAddrs(out)
}

// ---- Starting with administrator rights ----

var (
	shell32       = syscall.NewLazyDLL("shell32.dll")
	shellExecuteW = shell32.NewProc("ShellExecuteW")
	isAdmin       = shell32.NewProc("IsUserAnAdmin")
	messageBoxW   = syscall.NewLazyDLL("user32.dll").NewProc("MessageBoxW")
)

func isElevated() bool { r, _, _ := isAdmin.Call(); return r != 0 }

func shellExecute(verb, file, args string) error {
	v, _ := syscall.UTF16PtrFromString(verb)
	f, _ := syscall.UTF16PtrFromString(file)
	a, _ := syscall.UTF16PtrFromString(args)
	r, _, _ := shellExecuteW.Call(0, uintptr(unsafe.Pointer(v)), uintptr(unsafe.Pointer(f)), uintptr(unsafe.Pointer(a)), 0, 1)
	if r <= 32 {
		return fmt.Errorf("Windows returned error %d", r)
	}
	return nil
}

func startEngine(token string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if err := shellExecute("runas", self, "engine "+token); err != nil {
		return errors.New("ReflectTether needs administrator permission to route this computer's internet.")
	}
	if !waitForEngine(token, 30*time.Second, nil) {
		return errors.New("ReflectTether did not start. Details are in " + filepath.Join(stateDir(), "engine.log"))
	}
	return nil
}

func launcherWait() {}

func showError(msg string) {
	m, _ := syscall.UTF16PtrFromString(msg)
	t, _ := syscall.UTF16PtrFromString("ReflectTether")
	messageBoxW.Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), 0x10)
}

func watchParent(io.Reader, func()) {}

func onSignal(quit func()) {
	c := make(chan os.Signal, 1)
	signal.Notify(c, os.Interrupt, syscall.SIGTERM)
	go func() { <-c; quit() }()
}
