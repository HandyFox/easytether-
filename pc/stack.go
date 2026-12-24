package main

import (
	"context"
	"io"
	"net"
	"net/netip"
	"time"

	"gvisor.dev/gvisor/pkg/buffer"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/link/channel"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/udp"
	"gvisor.dev/gvisor/pkg/waiter"
)

const tunMTU = 1500

// tunDevice is the virtual network adapter: whole IP packets in and out.
type tunDevice interface {
	Read([]byte) (int, error)
	Write([]byte) (int, error)
	Close() error
}

// tunnel turns the computer's packets into connections made by the phone.
type tunnel struct {
	dev   tunDevice
	link  *Link
	stack *stack.Stack
	ep    *channel.Endpoint
	stop  context.CancelFunc
	dead  chan struct{}
}

func startTunnel(dev tunDevice, link *Link) *tunnel {
	ctx, cancel := context.WithCancel(context.Background())
	t := &tunnel{dev: dev, link: link, stop: cancel, dead: make(chan struct{})}
	t.ep = channel.New(1024, tunMTU, "")
	t.stack = stack.New(stack.Options{
		NetworkProtocols:   []stack.NetworkProtocolFactory{ipv4.NewProtocol},
		TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol, udp.NewProtocol},
	})
	sack := tcpip.TCPSACKEnabled(true)
	t.stack.SetTransportProtocolOption(tcp.ProtocolNumber, &sack)
	moderate := tcpip.TCPModerateReceiveBufferOption(true)
	t.stack.SetTransportProtocolOption(tcp.ProtocolNumber, &moderate)

	// Accept packets for every address: the whole internet is behind this adapter.
	t.stack.CreateNIC(1, t.ep)
	t.stack.SetPromiscuousMode(1, true)
	t.stack.SetSpoofing(1, true)
	t.stack.SetRouteTable([]tcpip.Route{{Destination: header.IPv4EmptySubnet, NIC: 1}})
	t.stack.SetTransportProtocolHandler(tcp.ProtocolNumber, tcp.NewForwarder(t.stack, 0, 1024, t.tcp).HandlePacket)
	t.stack.SetTransportProtocolHandler(udp.ProtocolNumber, udp.NewForwarder(t.stack, t.udp).HandlePacket)

	go func() {
		defer close(t.dead)
		buf := make([]byte, 65536)
		for {
			n, err := dev.Read(buf)
			if err != nil {
				return
			}
			if n < 20 || buf[0]>>4 != 4 {
				continue
			}
			pkt := stack.NewPacketBuffer(stack.PacketBufferOptions{Payload: buffer.MakeWithData(buf[:n])})
			t.ep.InjectInbound(header.IPv4ProtocolNumber, pkt)
			pkt.DecRef()
		}
	}()
	go func() {
		for {
			pkt := t.ep.ReadContext(ctx)
			if pkt.IsNil() {
				return
			}
			v := pkt.ToView()
			dev.Write(v.AsSlice())
			v.Release()
			pkt.DecRef()
		}
	}()
	return t
}

func (t *tunnel) close() {
	t.stop()
	t.dev.Close()
	t.ep.Close()
	t.link.close()
	go t.stack.Close()
}

func destination(id stack.TransportEndpointID) netip.AddrPort {
	return netip.AddrPortFrom(netip.AddrFrom4(id.LocalAddress.As4()), id.LocalPort)
}

func (t *tunnel) tcp(r *tcp.ForwarderRequest) {
	// Connect through the phone first, so a site that is down looks down to the program asking.
	remote, err := t.link.open(1, destination(r.ID()), 15*time.Second)
	if err != nil {
		r.Complete(true)
		return
	}
	var wq waiter.Queue
	ep, terr := r.CreateEndpoint(&wq)
	if terr != nil {
		r.Complete(true)
		remote.Close()
		return
	}
	r.Complete(false)
	ep.SocketOptions().SetKeepAlive(true)
	go t.splice(gonet.NewTCPConn(&wq, ep), remote.(*net.TCPConn))
}

func (t *tunnel) splice(local *gonet.TCPConn, remote *net.TCPConn) {
	defer local.Close()
	defer remote.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, err := io.Copy(local, &counted{remote, &t.link.down})
		local.CloseWrite()
		if err != nil {
			local.Close()
		}
	}()
	_, err := io.Copy(remote, &counted{local, &t.link.up})
	if err != nil {
		remote.Close()
	} else if !t.link.usb {
		remote.CloseWrite()
	}
	// adb drops both directions when one is closed, so over USB a finished sender
	// waits for the answer instead of announcing that it is done.
	select {
	case <-done:
	case <-time.After(2 * time.Minute):
	}
}

func (t *tunnel) udp(r *udp.ForwarderRequest) {
	dst := destination(r.ID())
	if a := dst.Addr(); a.IsMulticast() || a == netip.AddrFrom4([4]byte{255, 255, 255, 255}) || a == netip.AddrFrom4([4]byte{198, 18, 0, 3}) {
		return
	}
	var wq waiter.Queue
	ep, terr := r.CreateEndpoint(&wq)
	if terr != nil {
		return
	}
	local := gonet.NewUDPConn(t.stack, &wq, ep)
	go func() {
		defer local.Close()
		id := t.link.udp.add(func(_ netip.AddrPort, data []byte) { local.Write(data) })
		defer t.link.udp.remove(id)
		idle := 90 * time.Second
		if dst.Port() == 53 {
			idle = 12 * time.Second
		}
		buf := make([]byte, 65535)
		for {
			local.SetReadDeadline(time.Now().Add(idle))
			n, err := local.Read(buf)
			if err != nil {
				return
			}
			t.link.udp.send(id, dst, buf[:n])
		}
	}()
}

type counted struct {
	io.Reader
	n interface{ Add(int64) int64 }
}

func (c *counted) Read(p []byte) (int, error) {
	n, err := c.Reader.Read(p)
	c.n.Add(int64(n))
	return n, err
}
