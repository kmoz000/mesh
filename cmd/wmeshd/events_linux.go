//go:build linux

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"wantasticmesh/internal/hostapd"
	"wantasticmesh/internal/nl80211"
	"wantasticmesh/internal/transport"
)

// eventHub manages nl80211 and hostapd event listeners for the daemon's ppoll
// loop. It wraps both event sources and dispatches typed events to the daemon's
// state. eventHub implements hostapd.EventHandler so it can be passed to
// hostapd.NewListener at construction time; the daemon sets the callback fields
// after openEventHub returns, and dispatch reads them at call time.
type eventHub struct {
	nl    *nl80211.EventListener
	hapd  []*hostapd.Listener // one per AP interface
	nlBuf [4096]byte

	// ifacePath maps AP interface name to the hostapd control socket path,
	// populated once at open time so event callbacks can look up a socket
	// without walking /var/run on every event.
	ifacePath  map[string]string
	ifaceNames []string // ordered list of AP interface names

	// Callbacks set by the daemon after construction.
	onStaConnect    func(hostapd.StaEvent)
	onStaDisconnect func(hostapd.StaEvent)
	onCSAFinished   func(hostapd.CSAEvent)
	onDFS           func(hostapd.DFSEvent)
	onNL80211Event  func(nl80211.Event)
}

// Compile-time check: eventHub implements hostapd.EventHandler.
var _ hostapd.EventHandler = (*eventHub)(nil)

func (h *eventHub) OnStaConnect(ev hostapd.StaEvent) {
	if h.onStaConnect != nil {
		h.onStaConnect(ev)
	}
}

func (h *eventHub) OnStaDisconnect(ev hostapd.StaEvent) {
	if h.onStaDisconnect != nil {
		h.onStaDisconnect(ev)
	}
}

func (h *eventHub) OnCSAFinished(ev hostapd.CSAEvent) {
	if h.onCSAFinished != nil {
		h.onCSAFinished(ev)
	}
}

func (h *eventHub) OnDFS(ev hostapd.DFSEvent) {
	if h.onDFS != nil {
		h.onDFS(ev)
	}
}

// hostapdSock describes a discovered hostapd control socket.
type hostapdSock struct {
	dir   string // the hostapd-<radio> directory
	iface string // the AP interface name (socket basename)
	path  string // full socket path: dir/iface
}

// discoverHostapdSockets walks /var/run/hostapd-* directories and returns every
// UNIX socket found, each representing one AP interface under hostapd control.
// The pattern matches radio/guardchan.go:hostapdCtrlDir but discovers all
// interfaces rather than searching for one specific name.
func discoverHostapdSockets() []hostapdSock {
	const runDir = "/var/run"
	ents, err := os.ReadDir(runDir)
	if err != nil {
		return nil
	}
	var out []hostapdSock
	for _, ent := range ents {
		if !ent.IsDir() || !strings.HasPrefix(ent.Name(), "hostapd-") {
			continue
		}
		dir := filepath.Join(runDir, ent.Name())
		subs, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, sub := range subs {
			if sub.IsDir() {
				continue
			}
			sock := filepath.Join(dir, sub.Name())
			fi, err := os.Lstat(sock)
			if err != nil {
				continue
			}
			if fi.Mode()&os.ModeSocket == 0 {
				continue
			}
			out = append(out, hostapdSock{dir: dir, iface: sub.Name(), path: sock})
		}
	}
	return out
}

// openEventHub opens the nl80211 multicast event listener and discovers hostapd
// control sockets for each AP interface. It returns a hub even on partial
// failure (nl80211 may not be available on some targets); the error is non-nil
// only when nothing at all could be opened.
func openEventHub() (*eventHub, error) {
	h := &eventHub{ifacePath: make(map[string]string)}
	var nlErr error

	// Open nl80211 event listener for mlme, scan, and regulatory groups.
	nl, err := nl80211.OpenEventListener("mlme", "scan", "regulatory")
	if err != nil {
		nlErr = fmt.Errorf("nl80211 events: %w", err)
	} else {
		// Set the fd to non-blocking so the ppoll drain loop does not stall
		// the single-threaded daemon on the second Recv after the last queued
		// event (the fd inherits a 3s SO_RCVTIMEO from Open).
		if err := syscall.SetNonblock(nl.Fd(), true); err != nil {
			nl.Close()
			nlErr = fmt.Errorf("nl80211 nonblock: %w", err)
		} else {
			h.nl = nl
		}
	}

	// Discover hostapd control sockets and open a Listener per AP interface.
	socks := discoverHostapdSockets()
	for _, s := range socks {
		l, err := hostapd.NewListener(s.path, s.iface, h)
		if err != nil {
			fmt.Fprintf(os.Stderr, "events: hostapd %s: %v\n", s.iface, err)
			continue
		}
		h.hapd = append(h.hapd, l)
		h.ifacePath[s.iface] = s.path
		h.ifaceNames = append(h.ifaceNames, s.iface)
	}

	fmt.Fprintf(os.Stderr, "events: nl80211=%v hostapd_listeners=%d\n", h.nl != nil, len(h.hapd))

	if h.nl == nil && len(h.hapd) == 0 {
		if nlErr != nil {
			return nil, nlErr
		}
		return nil, fmt.Errorf("no event sources available")
	}

	// Return the hub AND the nl80211 error so the caller can log it while
	// still using the hostapd listeners that did open.
	return h, nlErr
}

// addToLoop registers the event hub's file descriptors with the daemon's ppoll
// loop. Must be called before loop.Run, which snapshots the fd set at entry.
func (h *eventHub) addToLoop(loop *transport.Loop) {
	if h == nil {
		return
	}

	// nl80211: drain all queued events on each ppoll wakeup.
	if h.nl != nil {
		loop.Add(h.nl.Fd(), func() {
			for {
				ev, err := h.nl.Recv(h.nlBuf[:])
				if err != nil {
					if err == syscall.EAGAIN || err == syscall.EWOULDBLOCK {
						return // drained
					}
					if err == syscall.ENOBUFS {
						fmt.Fprintln(os.Stderr, "events: nl80211 kernel buffer overrun (events dropped)")
						return
					}
					fmt.Fprintf(os.Stderr, "events: nl80211 recv: %v\n", err)
					return
				}
				if h.onNL80211Event != nil {
					h.onNL80211Event(ev)
				}
			}
		})
	}

	// hostapd: one Dispatch per ppoll wakeup per listener. Dispatch does one
	// short-deadline read and returns nil when no data is ready; level-triggered
	// ppoll re-fires if more data arrives.
	for _, l := range h.hapd {
		l := l // captured by the closure
		loop.Add(l.Fd(), func() {
			if err := l.Dispatch(); err != nil {
				fmt.Fprintf(os.Stderr, "events: hostapd dispatch: %v\n", err)
			}
		})
	}
}

// close releases all listeners. Safe to call more than once.
func (h *eventHub) close() {
	if h == nil {
		return
	}
	if h.nl != nil {
		h.nl.Close()
		h.nl = nil
	}
	for _, l := range h.hapd {
		l.Close()
	}
	h.hapd = nil
}
