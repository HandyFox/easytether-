package main

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"unsafe"
)

// wintun is a small binding to wintun.dll (https://www.wintun.net).
type wintun struct {
	mu               sync.RWMutex // held for writing only while closing
	adapter, session uintptr
	ready            syscall.Handle
	closed           bool
}

const (
	errorNoMoreItems = syscall.Errno(259)
	ringSize         = 0x800000
)

var (
	wintunDLL       *syscall.DLL
	wintunProc      = map[string]*syscall.Proc{}
	rtlMoveMemory   = syscall.NewLazyDLL("ntdll.dll").NewProc("RtlMoveMemory")
	wintunProcNames = []string{"WintunCreateAdapter", "WintunCloseAdapter", "WintunStartSession", "WintunEndSession",
		"WintunGetReadWaitEvent", "WintunReceivePacket", "WintunReleaseReceivePacket", "WintunAllocateSendPacket", "WintunSendPacket"}
)

func loadWintun() error {
	if wintunDLL != nil {
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	dll, err := syscall.LoadDLL(filepath.Join(filepath.Dir(exe), "wintun.dll")) // full path: never searches elsewhere
	if err != nil {
		return err
	}
	for _, n := range wintunProcNames {
		p, err := dll.FindProc(n)
		if err != nil {
			return err
		}
		wintunProc[n] = p
	}
	wintunDLL = dll
	return nil
}

func newWintun(name string) (*wintun, error) {
	if err := loadWintun(); err != nil {
		return nil, err
	}
	n, _ := syscall.UTF16PtrFromString(name)
	// A fixed id keeps Windows from treating every start as a brand new network.
	guid := [16]byte{0x52, 0x65, 0x66, 0x6c, 0x65, 0x63, 0x74, 0x40, 0x80, 0x65, 0x74, 0x68, 0x65, 0x72, 0x00, 0x01}
	w := &wintun{}
	var err error
	w.adapter, _, err = wintunProc["WintunCreateAdapter"].Call(uintptr(unsafe.Pointer(n)), uintptr(unsafe.Pointer(n)), uintptr(unsafe.Pointer(&guid)))
	if w.adapter == 0 {
		return nil, err
	}
	w.session, _, err = wintunProc["WintunStartSession"].Call(w.adapter, ringSize)
	if w.session == 0 {
		wintunProc["WintunCloseAdapter"].Call(w.adapter)
		return nil, err
	}
	ev, _, _ := wintunProc["WintunGetReadWaitEvent"].Call(w.session)
	w.ready = syscall.Handle(ev)
	return w, nil
}

func (w *wintun) Read(b []byte) (int, error) {
	for {
		w.mu.RLock()
		if w.closed {
			w.mu.RUnlock()
			return 0, os.ErrClosed
		}
		var size uint32
		p, _, err := wintunProc["WintunReceivePacket"].Call(w.session, uintptr(unsafe.Pointer(&size)))
		if p != 0 {
			n := min(int(size), len(b))
			rtlMoveMemory.Call(uintptr(unsafe.Pointer(&b[0])), p, uintptr(n))
			wintunProc["WintunReleaseReceivePacket"].Call(w.session, p)
			w.mu.RUnlock()
			return n, nil
		}
		w.mu.RUnlock()
		if !errors.Is(err, errorNoMoreItems) {
			return 0, err
		}
		// The short timeout is what notices Close; packets wake it at once.
		syscall.WaitForSingleObject(w.ready, 250)
	}
}

func (w *wintun) Write(b []byte) (int, error) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if w.closed || len(b) == 0 {
		return 0, os.ErrClosed
	}
	p, _, err := wintunProc["WintunAllocateSendPacket"].Call(w.session, uintptr(len(b)))
	if p == 0 {
		return 0, err // ring full: drop, as any network card would
	}
	rtlMoveMemory.Call(p, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
	wintunProc["WintunSendPacket"].Call(w.session, p)
	return len(b), nil
}

func (w *wintun) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.closed {
		w.closed = true
		wintunProc["WintunEndSession"].Call(w.session)
		wintunProc["WintunCloseAdapter"].Call(w.adapter)
	}
	return nil
}
