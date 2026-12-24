package main

import (
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// TestAdapter sends a web request through the real Wintun adapter to the phone simulator, which
// maps 203.0.113.10 to a web server on this machine. Needs administrator rights.
func TestAdapter(t *testing.T) {
	want := os.Getenv("REFLECT_ADAPTER_TEST")
	if want == "" {
		t.Skip("set REFLECT_ADAPTER_TEST to the text the test web server returns")
	}
	link := newLink("127.0.0.1:"+phonePort, false)
	if err := link.probe(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	dev, undo, err := openTun()
	if err != nil {
		t.Fatal(err)
	}
	defer undo()
	tun := startTunnel(dev, link)
	defer tun.close()
	for try := 0; ; try++ {
		resp, err := (&http.Client{Timeout: 5 * time.Second}).Get("http://203.0.113.10:8099/")
		if err == nil {
			b, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if strings.TrimSpace(string(b)) != want {
				t.Fatalf("got %q", b)
			}
			return
		}
		if try == 5 {
			t.Fatal(err)
		}
		time.Sleep(time.Second)
	}
}
