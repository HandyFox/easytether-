package main

import (
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestParseDevices(t *testing.T) {
	r, w := parseDevices("List of devices attached\nABC123\tdevice\nXYZ\tunauthorized\nQ\toffline\n\n")
	if !reflect.DeepEqual(r, []string{"ABC123"}) || !reflect.DeepEqual(w, []string{"XYZ"}) {
		t.Fatal(r, w)
	}
}

func TestPhoneNetworks(t *testing.T) {
	got := phoneNetworks([]string{"Home", "DIRECT-ab-HP Printer", "DIRECT-RT-Reflect-1234", "DIRECT-RT-Reflect-1234", ""})
	if !reflect.DeepEqual(got, []string{"DIRECT-RT-Reflect-1234", "DIRECT-ab-HP Printer"}) {
		t.Fatal(got)
	}
}

func TestPrivateAddrs(t *testing.T) {
	got := privateAddrs("default via 192.168.42.129 dev usb0\n0.0.0.0 0.0.0.0 8.8.8.8 192.168.42.129 999.1.1.1")
	if !reflect.DeepEqual(got, []string{"192.168.42.129"}) {
		t.Fatal(got)
	}
}

func TestPairRejectsBadInput(t *testing.T) {
	e := &engine{}
	for _, c := range [][2]string{{"", "password1"}, {"x\n[evil]", "password1"}, {strings.Repeat("a", 33), "password1"}, {"DIRECT-x", "short"}, {"DIRECT-x", "pass\nword1"}} {
		if e.pair(c[0], c[1]) == nil {
			t.Errorf("accepted %q", c)
		}
	}
}

func TestOnlyTheOwnersWindowIsServed(t *testing.T) {
	token := strings.Repeat("a", 64)
	h := handler(newEngine(), token, func() {})
	for _, c := range []struct {
		host, token string
		want        int
	}{{uiAddr, token, 200}, {uiAddr, "", 403}, {uiAddr, strings.Repeat("b", 64), 403}, {"evil.example", token, 403}} {
		r := httptest.NewRequest("GET", "/api/status", nil)
		r.Host = c.host
		r.Header.Set("X-Token", c.token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != c.want {
			t.Errorf("%v: got %d", c, w.Code)
		}
	}
}
