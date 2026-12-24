package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"
)

// Status is what the window shows.
type Status struct {
	Phase   string `json:"phase"` // idle, connecting, connected
	Message string `json:"message"`
	Error   string `json:"error"`
	Help    string `json:"help"` // pair, install, authorize, or empty
	Via     string `json:"via"`
	Phone   string `json:"phone"`
	Online  bool   `json:"online"`
	Since   int64  `json:"since"`
	Up      int64  `json:"up"`
	Down    int64  `json:"down"`
	Saved   string `json:"saved"`
}

type config struct {
	SSID string `json:"ssid"`
}

type engine struct {
	mu     sync.Mutex
	st     Status
	cfg    config
	link   *Link
	cancel context.CancelFunc
	done   chan struct{}
	busy   sync.Mutex // one Wi-Fi or adb job at a time
}

func newEngine() *engine {
	e := &engine{}
	e.st.Phase = "idle"
	if b, err := os.ReadFile(filepath.Join(stateDir(), "phone.json")); err == nil {
		json.Unmarshal(b, &e.cfg)
	}
	return e
}

func (e *engine) status() Status {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.st
	s.Saved = e.cfg.SSID
	if e.link != nil {
		s.Up, s.Down = e.link.up.Load(), e.link.down.Load()
	}
	return s
}

func (e *engine) set(f func(*Status)) {
	e.mu.Lock()
	f(&e.st)
	e.mu.Unlock()
}

func (e *engine) say(msg string) {
	log.Print(msg)
	e.set(func(s *Status) { s.Message = msg })
}

func (e *engine) start() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	e.cancel, e.done = cancel, make(chan struct{})
	e.st = Status{Phase: "connecting", Message: "Looking for your phone"}
	go e.run(ctx, e.done)
}

func (e *engine) stop() {
	e.mu.Lock()
	cancel, done := e.cancel, e.done
	e.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
}

// problem is an error with a next step the window can offer.
type problem struct{ msg, help string }

func (p problem) Error() string { return p.msg }

func (e *engine) run(ctx context.Context, done chan struct{}) {
	defer close(done)
	var last error
	hadLink := false
	for tries := 0; ctx.Err() == nil; {
		link, err := e.find(ctx)
		if err == nil {
			err = e.carry(ctx, link)
			if err == nil {
				hadLink, tries = true, 0
				if ctx.Err() == nil {
					e.set(func(s *Status) { *s = Status{Phase: "connecting", Message: "Lost the phone. Reconnecting"} })
				}
			}
		}
		if err != nil {
			last = err
			tries++
			log.Print("attempt failed: ", err)
			// A dropped phone gets a few minutes to come back. A first connection reports quickly.
			if !hadLink || tries >= 8 {
				break
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(3 * time.Second):
		}
	}
	leavePhoneWifi()
	e.mu.Lock()
	e.st = Status{Phase: "idle"}
	if ctx.Err() == nil && last != nil {
		e.st.Error = last.Error()
		var p problem
		if errors.As(last, &p) {
			e.st.Help = p.help
		}
	}
	e.cancel()
	e.cancel = nil
	e.mu.Unlock()
}

// find tries Wi-Fi Direct first and falls back to USB.
func (e *engine) find(ctx context.Context) (*Link, error) {
	e.busy.Lock()
	defer e.busy.Unlock()

	wifi := newLink(phoneOnWifi+":"+phonePort, false)
	if wifi.probe(1500*time.Millisecond) == nil {
		return wifi, nil
	}

	// A plugged-in phone tells us its Wi-Fi details, so nobody has to type them.
	usb, usbErr := findUSB(ctx, e.say)
	if usb != nil && usb.info.SSID != "" {
		if usb.info.SSID != e.savedSSID() {
			e.say("Learning the phone's Wi-Fi details over USB")
		}
		if err := e.pair(usb.info.SSID, usb.info.Pass); err != nil {
			log.Print("could not save Wi-Fi details: ", err)
		}
	}

	var wifiErr error
	if ssid := e.savedSSID(); ssid != "" {
		e.say("Joining " + ssid + " over Wi-Fi Direct")
		if wifiErr = joinPhoneWifi(ctx, ssid); wifiErr == nil {
			for end := time.Now().Add(15 * time.Second); time.Now().Before(end) && ctx.Err() == nil; {
				if wifiErr = wifi.probe(2 * time.Second); wifiErr == nil {
					return wifi, nil
				}
				time.Sleep(500 * time.Millisecond)
			}
		}
		log.Print("Wi-Fi Direct: ", wifiErr)
		leavePhoneWifi()
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if usb != nil {
		e.say("Wi-Fi Direct did not connect. Using USB")
		return usb, nil
	}

	// Last chance: the phone is sharing some other way (its own USB tethering or hotspot).
	for _, gw := range gateways() {
		l := newLink(gw+":"+phonePort, false)
		if l.probe(1500*time.Millisecond) == nil {
			return l, nil
		}
	}
	var p problem
	if errors.As(usbErr, &p) {
		return nil, p
	}
	if e.savedSSID() == "" {
		return nil, problem{"No phone is set up yet.", "pair"}
	}
	return nil, problem{"Could not reach the phone. Check that ReflectTether is open on it and says Sharing, or plug in a USB cable.", "pair"}
}

func (e *engine) carry(ctx context.Context, link *Link) error {
	e.say("Setting up the network adapter")
	dev, undo, err := openTun()
	if err != nil {
		return err
	}
	t := startTunnel(dev, link)
	defer t.close()
	defer undo()
	via := "Wi-Fi Direct"
	if link.usb {
		via = "USB"
	} else if link.addr != phoneOnWifi+":"+phonePort {
		via = "the phone's network"
	}
	e.mu.Lock()
	e.link = link
	e.st = Status{Phase: "connected", Via: via, Phone: link.info.Name, Online: link.info.Online, Since: time.Now().Unix()}
	e.mu.Unlock()
	log.Print("connected over ", via)
	defer e.set(func(*Status) { e.link = nil })
	misses := 0
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.dead:
			return nil
		case <-time.After(4 * time.Second):
		}
		if err := link.probe(4 * time.Second); err != nil {
			if misses++; misses >= 3 {
				log.Print("phone stopped answering: ", err)
				return nil
			}
			continue
		}
		misses = 0
		e.set(func(s *Status) { s.Online = link.info.Online })
	}
}

func (e *engine) savedSSID() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cfg.SSID
}

var printable = regexp.MustCompile(`^[ -~]+$`)

// pair hands the network name and password to the operating system and remembers only the name.
func (e *engine) pair(ssid, pass string) error {
	if len(ssid) < 1 || len(ssid) > 32 || !printable.MatchString(ssid) {
		return errors.New("Type the network name exactly as the phone shows it.")
	}
	if len(pass) < 8 || len(pass) > 63 || !printable.MatchString(pass) {
		return errors.New("The password has at least 8 characters. Type it exactly as the phone shows it.")
	}
	if err := savePhoneWifi(ssid, pass); err != nil {
		return err
	}
	e.mu.Lock()
	e.cfg.SSID = ssid
	b, _ := json.Marshal(e.cfg)
	e.mu.Unlock()
	if err := os.MkdirAll(stateDir(), 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(stateDir(), "phone.json"), b, 0o644)
}

var ipv4Text = regexp.MustCompile(`\b\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}\b`)

// privateAddrs picks the private addresses out of a routing table listing.
func privateAddrs(text string) []string {
	var out []string
	seen := map[string]bool{}
	for _, s := range ipv4Text.FindAllString(text, -1) {
		a, err := netip.ParseAddr(s)
		if err == nil && a.IsPrivate() && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
