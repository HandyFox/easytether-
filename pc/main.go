// ReflectTether for Windows and Linux: gives this computer the phone's mobile data.
package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"time"
)

const uiAddr = "127.0.0.1:47655"

var version = "dev"

//go:embed ui.html
var uiPage []byte

func main() {
	switch arg(1) {
	case "":
		launch()
	case "engine":
		runEngine()
	case "link": // for tests and headless use: reflecttether link 192.168.49.1:8228
		linkOnly(arg(2))
	case "version":
		fmt.Println("ReflectTether", version)
	default:
		fmt.Println("Run ReflectTether with no options to open it.")
	}
}

func arg(i int) string {
	if len(os.Args) > i {
		return os.Args[i]
	}
	return ""
}

// launch runs as the ordinary user: it starts the engine if needed and opens the window.
func launch() {
	token, err := userToken()
	if err != nil {
		showError(err.Error())
		os.Exit(1)
	}
	if !engineAnswers(token) {
		if err := startEngine(token); err != nil {
			showError(err.Error())
			os.Exit(1)
		}
	}
	url := "http://" + uiAddr + "/#" + token
	if err := openURL(url); err != nil {
		showError("Open this address in your browser: " + url)
	}
	launcherWait()
}

// userToken is the secret that lets this user's window, and no other program's, control the engine.
func userToken() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "ReflectTether", "token")
	if b, err := os.ReadFile(path); err == nil && len(b) == 64 {
		return string(b), nil
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := hex.EncodeToString(raw)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	return token, os.WriteFile(path, []byte(token), 0o600)
}

func engineAnswers(token string) bool {
	req, _ := http.NewRequest("GET", "http://"+uiAddr+"/api/status", nil)
	req.Header.Set("X-Token", token)
	resp, err := (&http.Client{Timeout: 2 * time.Second}).Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == 200
}

func waitForEngine(token string, limit time.Duration, exited chan error) bool {
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		if engineAnswers(token) {
			return true
		}
		select {
		case <-exited:
			return false
		default:
		}
	}
	return false
}

func runEngine() {
	if !isElevated() {
		fmt.Fprintln(os.Stderr, "The engine needs administrator rights.")
		os.Exit(1)
	}
	os.MkdirAll(stateDir(), 0o755)
	if f, err := os.Create(filepath.Join(stateDir(), "engine.log")); err == nil {
		log.SetOutput(io.MultiWriter(f, os.Stderr))
	}
	var parent io.Reader
	token := arg(2)
	if token == "" {
		in := bufio.NewReader(os.Stdin)
		line, _ := in.ReadString('\n')
		token, parent = strings.TrimSpace(line), in
	}
	if len(token) != 64 {
		log.Fatal("no token")
	}
	restoreDNS()
	e := newEngine()
	quit := func() {
		e.stop()
		os.Exit(0)
	}
	if parent != nil {
		watchParent(parent, quit)
	}
	onSignal(quit)
	log.Print("ReflectTether ", version)
	log.Fatal(http.ListenAndServe(uiAddr, handler(e, token, quit)))
}

func handler(e *engine, token string, quit func()) http.Handler {
	var seen atomic.Int64
	seen.Store(time.Now().Unix())
	go func() { // nobody is looking and nothing is connected: do not linger with administrator rights
		for range time.Tick(time.Minute) {
			if e.status().Phase == "idle" && time.Now().Unix()-seen.Load() > 600 {
				quit()
			}
		}
	}()
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; connect-src 'self'; frame-ancestors 'none'")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(uiPage)
	})
	api := func(path, method string, f func(r *http.Request) (any, error)) {
		mux.HandleFunc("/api/"+path, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != method || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Token")), []byte(token)) != 1 {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			seen.Store(time.Now().Unix())
			v, err := f(r)
			if err != nil {
				v = map[string]string{"error": err.Error()}
			} else if v == nil {
				v = map[string]bool{"ok": true}
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(v)
		})
	}
	api("status", "GET", func(*http.Request) (any, error) { return e.status(), nil })
	api("connect", "POST", func(*http.Request) (any, error) { e.start(); return nil, nil })
	api("disconnect", "POST", func(*http.Request) (any, error) { e.stop(); return nil, nil })
	api("scan", "GET", func(*http.Request) (any, error) {
		e.busy.Lock()
		defer e.busy.Unlock()
		return phoneNetworks(scanWifi()), nil
	})
	api("pair", "POST", func(r *http.Request) (any, error) {
		var in struct{ SSID, Pass string }
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&in); err != nil {
			return nil, err
		}
		if err := e.pair(strings.TrimSpace(in.SSID), strings.TrimSpace(in.Pass)); err != nil {
			return nil, err
		}
		e.start()
		return nil, nil
	})
	api("install", "POST", func(r *http.Request) (any, error) {
		e.busy.Lock()
		err := installOnPhone(context.Background())
		e.busy.Unlock()
		if err == nil {
			e.start()
		}
		return nil, err
	})
	api("quit", "POST", func(*http.Request) (any, error) {
		time.AfterFunc(300*time.Millisecond, quit)
		return nil, nil
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != uiAddr { // a web page pretending to be us through DNS
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// phoneNetworks keeps Wi-Fi Direct networks, with ReflectTether phones first.
func phoneNetworks(all []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, s := range all {
		s = strings.TrimSpace(s)
		if strings.HasPrefix(s, "DIRECT-") && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return strings.Contains(out[i], "Reflect") && !strings.Contains(out[j], "Reflect")
	})
	return out
}

func linkOnly(addr string) {
	l := newLink(addr, false)
	if err := l.probe(5 * time.Second); err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	onSignal(cancel)
	if err := newEngine().carry(ctx, l); err != nil {
		log.Fatal(err)
	}
}
