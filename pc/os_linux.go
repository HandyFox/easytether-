package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const (
	tunName    = "reflect0"
	wifiName   = "ReflectTether"
	wifiFile   = "/etc/NetworkManager/system-connections/ReflectTether.nmconnection"
	resolvConf = "/etc/resolv.conf"
	resolvSave = "/etc/resolv.conf.reflecttether"
)

func stateDir() string         { return "/var/lib/reflecttether" }
func apkPath() string          { return "/usr/share/reflecttether/ReflectTether.apk" }
func hideWindow(*exec.Cmd)     {}
func adbPath() string          { p, _ := exec.LookPath("adb"); return p }
func openURL(url string) error { return exec.Command("xdg-open", url).Start() }
func isElevated() bool         { return os.Geteuid() == 0 }

func run(timeout time.Duration, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err := cmd.CombinedOutput()
	if err != nil {
		err = fmt.Errorf("%s: %s (%w)", name, strings.TrimSpace(string(out)), err)
	}
	return string(out), err
}

// ---- Virtual adapter ----

func openTun() (tunDevice, func(), error) {
	fd, err := syscall.Open("/dev/net/tun", syscall.O_RDWR|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("Could not create the network adapter: %w", err)
	}
	var req [40]byte
	copy(req[:15], tunName)
	*(*uint16)(unsafe.Pointer(&req[16])) = syscall.IFF_TUN | syscall.IFF_NO_PI
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), syscall.TUNSETIFF, uintptr(unsafe.Pointer(&req[0]))); e != 0 {
		syscall.Close(fd)
		return nil, nil, fmt.Errorf("Could not create the network adapter: %w", e)
	}
	syscall.SetNonblock(fd, true)
	dev := os.NewFile(uintptr(fd), "tun")
	restore := func() {}
	steps := [][]string{
		{"addr", "add", "198.18.0.1/30", "dev", tunName},
		{"link", "set", tunName, "mtu", fmt.Sprint(tunMTU), "txqueuelen", "1000", "up"},
		// Two halves beat any existing default route without touching it.
		{"route", "add", "0.0.0.0/1", "dev", tunName},
		{"route", "add", "128.0.0.0/1", "dev", tunName},
	}
	for _, s := range steps {
		if _, err := run(5*time.Second, "ip", s...); err != nil {
			dev.Close()
			return nil, nil, err
		}
	}
	restore = setDNS()
	return dev, restore, nil
}

func setDNS() func() {
	if _, err := run(5*time.Second, "resolvectl", "dns", tunName, virtualDNS); err == nil {
		run(5*time.Second, "resolvectl", "domain", tunName, "~.")
		run(5*time.Second, "resolvectl", "default-route", tunName, "yes")
		run(5*time.Second, "resolvectl", "flush-caches")
		return func() { run(5*time.Second, "resolvectl", "revert", tunName) } // needs the adapter to exist
	}
	// No systemd-resolved (LMDE, for example): swap the file and put it back afterwards.
	restoreDNS()
	if err := os.Rename(resolvConf, resolvSave); err != nil && !os.IsNotExist(err) {
		log.Print("dns: ", err)
		return func() {}
	}
	if err := os.WriteFile(resolvConf, []byte("# Temporary, from ReflectTether\nnameserver "+virtualDNS+"\n"), 0o644); err != nil {
		log.Print("dns: ", err)
	}
	return restoreDNS
}

// restoreDNS also runs at startup, in case the computer lost power while connected.
func restoreDNS() {
	if _, err := os.Lstat(resolvSave); err == nil {
		os.Rename(resolvSave, resolvConf)
	}
}

// ---- Wi-Fi Direct, joined through NetworkManager like any other Wi-Fi network ----

func savePhoneWifi(ssid, pass string) error {
	var raw strings.Builder
	for i := 0; i < len(ssid); i++ {
		fmt.Fprintf(&raw, "%d;", ssid[i])
	}
	text := `[connection]
id=` + wifiName + `
type=wifi
autoconnect=false

[wifi]
mode=infrastructure
powersave=2
ssid=` + raw.String() + `

[wifi-security]
key-mgmt=wpa-psk
psk=` + strings.ReplaceAll(strings.ReplaceAll(pass, `\`, `\\`), " ", `\s`) + `

[ipv4]
method=auto
never-default=true
ignore-auto-dns=true

[ipv6]
method=disabled
`
	if old, err := os.ReadFile(wifiFile); err == nil && string(old) == text {
		return nil
	}
	if err := os.WriteFile(wifiFile, []byte(text), 0o600); err != nil {
		return fmt.Errorf("Could not save the phone's Wi-Fi details: %w", err)
	}
	os.Chmod(wifiFile, 0o600)
	_, err := run(10*time.Second, "nmcli", "connection", "load", wifiFile)
	return err
}

func joinPhoneWifi(ctx context.Context, ssid string) error {
	run(15*time.Second, "nmcli", "-t", "device", "wifi", "list", "--rescan", "yes")
	if ctx.Err() != nil {
		return ctx.Err()
	}
	_, err := run(35*time.Second, "nmcli", "-w", "30", "connection", "up", "id", wifiName)
	return err
}

func leavePhoneWifi() {
	run(10*time.Second, "nmcli", "connection", "down", "id", wifiName)
}

func scanWifi() []string {
	out, _ := run(20*time.Second, "nmcli", "-t", "-e", "no", "-f", "SSID", "device", "wifi", "list", "--rescan", "yes")
	return strings.Split(out, "\n")
}

func gateways() []string {
	out, _ := run(5*time.Second, "ip", "-4", "route", "show", "default")
	return privateAddrs(out)
}

// ---- Starting with administrator rights ----

// startEngine asks for the password, starts the engine as root and stays as its parent.
func startEngine(token string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command("pkexec", self, "engine")
	var errs bytes.Buffer
	cmd.Stderr = io.MultiWriter(os.Stderr, &errs)
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	io.WriteString(in, token+"\n")
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	if !waitForEngine(token, 2*time.Minute, exited) {
		return errors.New("ReflectTether needs administrator permission to route this computer's internet.")
	}
	engineExit = exited
	return nil
}

var engineExit chan error

func launcherWait() {
	if engineExit != nil {
		<-engineExit
	}
}

func showError(msg string) {
	fmt.Fprintln(os.Stderr, msg)
	exec.Command("zenity", "--error", "--title=ReflectTether", "--text="+msg).Run()
}

// watchParent ends the engine when the launcher goes away, for example at logout.
func watchParent(r io.Reader, quit func()) {
	go func() {
		io.Copy(io.Discard, r)
		quit()
	}()
}

func onSignal(quit func()) {
	c := make(chan os.Signal, 1)
	signal.Notify(c, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	go func() { <-c; quit() }()
}
