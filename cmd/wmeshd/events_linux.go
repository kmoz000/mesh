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
	hapd  map[string]hostapdEntry // keyed by control socket path
	nlBuf [4096]byte

	// ifacePath maps AP interface name to the hostapd control socket path,
	// populated once at open time so event callbacks can look up a socket
	// without walking /var/run on every event.
	ifacePath  map[string]string
	ifaceNames []string             // ordered list of AP interface names
	discover   func() []hostapdSock // nil uses /var/run; tests supply a temp tree
	failed     map[string]bool      // reconnect even if a failed socket inode is unchanged

	// Callbacks set by the daemon after construction.
	onStaConnect    func(hostapd.StaEvent)
	onStaDisconnect func(hostapd.StaEvent)
	onBTMResponse   func(hostapd.BTMResponseEvent)
	onCSAFinished   func(hostapd.CSAEvent)
	onDFS           func(hostapd.DFSEvent)
	onNL80211Event  func(nl80211.Event)
}

type hostapdEntry struct {
	listener *hostapd.Listener
	socket   hostapdSock
}

type hostapdRefresh struct {
	retired []string
	added   []string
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

func (h *eventHub) OnBTMResponse(ev hostapd.BTMResponseEvent) {
	if h.onBTMResponse != nil {
		h.onBTMResponse(ev)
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
	info  os.FileInfo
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
			out = append(out, hostapdSock{dir: dir, iface: sub.Name(), path: sock, info: fi})
		}
	}
	return out
}

// openEventHub opens the nl80211 multicast event listener and discovers hostapd
// control sockets for each AP interface. It returns a hub even on partial
// failure (nl80211 may not be available on some targets); the error is non-nil
// only when nothing at all could be opened.
func openEventHub() (*eventHub, error) {
	h := &eventHub{ifacePath: make(map[string]string), hapd: make(map[string]hostapdEntry)}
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

	// Open currently available sockets. The tick retries missing sockets and
	// replaces listeners when hostapd recreates a socket after a restart.
	h.refreshHostapd(nil)

	fmt.Fprintf(os.Stderr, "events: nl80211=%v hostapd_listeners=%d\n", h.nl != nil, len(h.hapd))

	if h.nl == nil && len(h.hapd) == 0 {
		if nlErr != nil {
			return h, nlErr
		}
		return h, fmt.Errorf("no event sources available")
	}

	// Return the hub AND the nl80211 error so the caller can log it while
	// still using the hostapd listeners that did open.
	return h, nlErr
}

// refreshHostapd reconciles listener sockets with the current hostapd socket
// files. The old listener is removed before its fd can be reused. It reports
// retired paths for station cleanup and added paths for beacon IE injection.
// Call it on the Loop goroutine, including from a tick callback.
func (h *eventHub) refreshHostapd(loop *transport.Loop) hostapdRefresh {
	if h == nil {
		return hostapdRefresh{}
	}
	if h.hapd == nil {
		h.hapd = make(map[string]hostapdEntry)
	}
	if h.failed == nil {
		h.failed = make(map[string]bool)
	}
	discover := h.discover
	if discover == nil {
		discover = discoverHostapdSockets
	}
	socks := discover()
	seen := make(map[string]hostapdSock, len(socks))
	for _, s := range socks {
		seen[s.path] = s
	}
	var result hostapdRefresh
	for path, old := range h.hapd {
		s, exists := seen[path]
		if exists && os.SameFile(old.socket.info, s.info) && !h.failed[path] {
			continue
		}
		if loop != nil {
			loop.Remove(old.listener.Fd())
		}
		_ = old.listener.Close()
		delete(h.hapd, path)
		delete(h.failed, path)
		result.retired = append(result.retired, path)
	}
	h.ifacePath = make(map[string]string)
	h.ifaceNames = h.ifaceNames[:0]
	for _, s := range socks {
		entry, exists := h.hapd[s.path]
		if !exists {
			l, err := hostapd.NewListener(s.path, s.iface, h)
			if err != nil {
				fmt.Fprintf(os.Stderr, "events: hostapd %s: %v\n", s.iface, err)
				continue
			}
			entry = hostapdEntry{listener: l, socket: s}
			h.hapd[s.path] = entry
			result.added = append(result.added, s.path)
			if loop != nil {
				h.addHostapdToLoop(loop, s.path, l)
			}
		}
		h.ifacePath[s.iface] = s.path
		h.ifaceNames = append(h.ifaceNames, s.iface)
	}
	return result
}

// addToLoop registers the event hub's initial file descriptors with the
// daemon's ppoll loop. refreshHostapd can later replace hostapd listeners.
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
	for _, entry := range h.hapd {
		h.addHostapdToLoop(loop, entry.socket.path, entry.listener)
	}
}

func (h *eventHub) addHostapdToLoop(loop *transport.Loop, path string, l *hostapd.Listener) {
	retire := func(err error) {
		fmt.Fprintf(os.Stderr, "events: hostapd %s: %v; reconnecting\n", path, err)
		h.failed[path] = true
		loop.Remove(l.Fd())
		_ = l.Close()
	}
	loop.AddWithFault(l.Fd(), func() {
		if err := l.Dispatch(); err != nil {
			retire(err)
		}
	}, func() { retire(hostapd.ErrRequest) })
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
	for _, entry := range h.hapd {
		entry.listener.Close()
	}
	h.hapd = nil
}
