package main

import (
	"context"
	"errors"
	"log"
	"os"
	"os/exec"
	"strings"
	"time"
)

const appID = "com.reflecttether"

func adb(ctx context.Context, timeout time.Duration, args ...string) (string, error) {
	path := adbPath()
	if path == "" {
		return "", errors.New("adb not found")
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.WaitDelay = time.Second // the adb server it may start keeps the pipe open
	hideWindow(cmd)
	out, err := cmd.CombinedOutput()
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil
	}
	return strings.TrimSpace(string(out)), err
}

// parseDevices splits "adb devices" output into usable phones and ones still waiting for permission.
func parseDevices(out string) (ready, waiting []string) {
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) != 2 {
			continue
		}
		switch f[1] {
		case "device":
			ready = append(ready, f[0])
		case "unauthorized", "authorizing":
			waiting = append(waiting, f[0])
		}
	}
	return
}

func usbPhones(ctx context.Context) ([]string, error) {
	adb(ctx, 10*time.Second, "start-server")
	out, err := adb(ctx, 5*time.Second, "devices")
	if err != nil {
		return nil, err
	}
	ready, waiting := parseDevices(out)
	if len(ready) == 0 && len(waiting) > 0 {
		return nil, problem{"The phone is asking to allow USB debugging. Choose Allow on the phone, then try again.", "authorize"}
	}
	if len(ready) == 0 {
		return nil, errors.New("no phone on USB")
	}
	return ready, nil
}

func findUSB(ctx context.Context, say func(string)) (*Link, error) {
	phones, err := usbPhones(ctx)
	if err != nil {
		return nil, err
	}
	for _, serial := range phones {
		port, ferr := adb(ctx, 5*time.Second, "-s", serial, "forward", "tcp:0", "localabstract:reflecttether")
		if ferr != nil {
			err = errors.New(port)
			continue
		}
		f := strings.Fields(port)
		if len(f) == 0 {
			continue
		}
		l := newLink("127.0.0.1:"+f[len(f)-1], true)
		if l.probe(3*time.Second) == nil {
			return l, nil
		}
		say("Opening ReflectTether on the phone")
		out, _ := adb(ctx, 10*time.Second, "-s", serial, "shell", "am", "start", "-n", appID+"/.MainActivity")
		if strings.Contains(out, "does not exist") {
			err = problem{"The phone is plugged in, but ReflectTether is not installed on it.", "install"}
			continue
		}
		for i := 0; i < 20 && ctx.Err() == nil; i++ {
			// Wait a little for the Wi-Fi name too, so the first connection can use Wi-Fi Direct.
			if l.probe(2*time.Second) == nil && (l.info.SSID != "" || i >= 14) {
				return l, nil
			}
			time.Sleep(700 * time.Millisecond)
		}
		if l.probe(2*time.Second) == nil {
			return l, nil
		}
		err = problem{"ReflectTether opened on the phone but is not sharing. Look at the phone for a question to answer.", "authorize"}
	}
	return nil, err
}

// installOnPhone puts the bundled phone app on a plugged-in phone.
func installOnPhone(ctx context.Context) error {
	apk := apkPath()
	if _, err := os.Stat(apk); err != nil {
		return errors.New("The phone app file is missing from this installation.")
	}
	phones, err := usbPhones(ctx)
	if err != nil {
		var p problem
		if errors.As(err, &p) {
			return p
		}
		return errors.New("No phone found on USB. Plug it in and turn on USB debugging in its Developer options.")
	}
	serial := phones[0]
	install := func() (string, error) { return adb(ctx, 3*time.Minute, "-s", serial, "install", "-r", "-g", apk) }
	out, err := install()
	if strings.Contains(out, "INSTALL_FAILED_UPDATE_INCOMPATIBLE") {
		// Same app signed with a different key, for example a build made on another computer.
		adb(ctx, time.Minute, "-s", serial, "uninstall", appID)
		out, err = install()
	}
	log.Print("install: ", out)
	if err != nil || !strings.Contains(out, "Success") {
		if i := strings.Index(out, "INSTALL_"); i >= 0 {
			out = strings.FieldsFunc(out[i:], func(r rune) bool { return r == ']' || r == ':' || r == '\n' })[0]
		}
		return errors.New("The phone refused the app: " + out)
	}
	return nil
}
