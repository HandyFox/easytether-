package main

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"
)

const (
	phonePort   = "8228"
	phoneOnWifi = "192.168.49.1" // Android always takes this address in a Wi-Fi Direct group
	virtualDNS  = "198.18.0.2"   // the phone replaces this with its carrier's DNS servers
)

// PhoneInfo is what the phone says about itself.
type PhoneInfo struct {
	App     string `json:"app"`
	Version int    `json:"version"`
	Name    string `json:"name"`
	Online  bool   `json:"online"`
	SSID    string `json:"ssid"` // sent only over USB
	Pass    string `json:"pass"` // sent only over USB
}

// Link is a working path to the phone, over Wi-Fi or USB.
type Link struct {
	addr string
	usb  bool
	info PhoneInfo
	udp  *udpMux
	up   atomic.Int64
	down atomic.Int64
}

func newLink(addr string, usb bool) *Link {
	l := &Link{addr: addr, usb: usb}
	l.udp = &udpMux{link: l, flows: map[uint32]func(netip.AddrPort, []byte){}}
	return l
}

var errRefused = errors.New("refused by remote")

func (l *Link) open(cmd byte, dst netip.AddrPort, timeout time.Duration) (net.Conn, error) {
	c, err := net.DialTimeout("tcp", l.addr, timeout)
	if err != nil {
		return nil, err
	}
	c.SetDeadline(time.Now().Add(timeout))
	ip := dst.Addr().As4()
	// The greeting and the request go out together, which saves a round trip per connection.
	req := append([]byte{5, 1, 0, 5, cmd, 0, 1}, ip[:]...)
	req = binary.BigEndian.AppendUint16(req, dst.Port())
	if _, err = c.Write(req); err == nil {
		var rep [12]byte
		if _, err = io.ReadFull(c, rep[:]); err == nil {
			if rep[0] != 5 || rep[2] != 5 {
				err = errors.New("not a ReflectTether phone")
			} else if rep[3] != 0 {
				err = errRefused
			}
		}
	}
	if err != nil {
		c.Close()
		return nil, err
	}
	c.SetDeadline(time.Time{})
	return c, nil
}

func (l *Link) probe(timeout time.Duration) error {
	c, err := l.open(0x84, netip.AddrPortFrom(netip.IPv4Unspecified(), 0), timeout)
	if err != nil {
		return err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(timeout))
	line, err := bufio.NewReader(io.LimitReader(c, 4096)).ReadBytes('\n')
	if err != nil {
		return err
	}
	var info PhoneInfo
	if err := json.Unmarshal(line, &info); err != nil {
		return err
	}
	if info.App != "ReflectTether" {
		return errors.New("not a ReflectTether phone")
	}
	if info.Version != 1 {
		return fmt.Errorf("the phone app is version %d; update ReflectTether on this computer", info.Version)
	}
	l.info = info
	return nil
}

func (l *Link) close() { l.udp.reset() }

// udpMux carries all UDP over one stream. Frame layout is documented in UdpMux.java.
type udpMux struct {
	link  *Link
	mu    sync.Mutex
	conn  net.Conn
	next  uint32
	flows map[uint32]func(netip.AddrPort, []byte)
}

func (m *udpMux) add(recv func(netip.AddrPort, []byte)) uint32 {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.next++
	m.flows[m.next] = recv
	return m.next
}

func (m *udpMux) remove(id uint32) {
	m.mu.Lock()
	delete(m.flows, id)
	m.mu.Unlock()
}

func (m *udpMux) send(id uint32, dst netip.AddrPort, data []byte) error {
	if len(data) > 65000 {
		return errors.New("packet too large")
	}
	ip := dst.Addr().As4()
	f := make([]byte, 0, 13+len(data))
	f = binary.BigEndian.AppendUint16(f, uint16(11+len(data)))
	f = binary.BigEndian.AppendUint32(f, id)
	f = append(f, 1)
	f = append(f, ip[:]...)
	f = binary.BigEndian.AppendUint16(f, dst.Port())
	f = append(f, data...)

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.conn == nil {
		c, err := m.link.open(0x83, netip.AddrPortFrom(netip.IPv4Unspecified(), 0), 5*time.Second)
		if err != nil {
			return err
		}
		m.conn = c
		go m.receive(c)
	}
	m.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if _, err := m.conn.Write(f); err != nil {
		m.conn.Close()
		m.conn = nil
		return err
	}
	m.link.up.Add(int64(len(data)))
	return nil
}

func (m *udpMux) receive(c net.Conn) {
	r := bufio.NewReaderSize(c, 65536)
	var head [2]byte
	for {
		if _, err := io.ReadFull(r, head[:]); err != nil {
			break
		}
		f := make([]byte, binary.BigEndian.Uint16(head[:]))
		if _, err := io.ReadFull(r, f); err != nil {
			break
		}
		if len(f) < 11 || f[4] != 1 {
			continue
		}
		from := netip.AddrPortFrom(netip.AddrFrom4([4]byte(f[5:9])), binary.BigEndian.Uint16(f[9:11]))
		m.mu.Lock()
		recv := m.flows[binary.BigEndian.Uint32(f)]
		m.mu.Unlock()
		if recv != nil {
			m.link.down.Add(int64(len(f) - 11))
			recv(from, f[11:])
		}
	}
	c.Close()
	m.mu.Lock()
	if m.conn == c {
		m.conn = nil
	}
	m.mu.Unlock()
}

func (m *udpMux) reset() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.conn != nil {
		m.conn.Close()
		m.conn = nil
	}
}
