//go:build linux

// Package hostapd speaks the hostapd per-interface UNIX datagram control
// protocol using only the Go standard library.
//
// This is the vendor-aligned control path EasyMesh itself drives: STATUS, the
// associated-station list (topology input), and CHAN_SWITCH (CSA) with the
// unsolicited event stream (AP-CSA-FINISHED) that lets an actuation be confirmed
// by event instead of by a blind sleep. It issues no QCA vendor nl80211 command.
package hostapd

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Conn is an open control connection to one hostapd interface socket.
type Conn struct {
	c      *net.UnixConn
	path   string
	local  string
	mu     sync.Mutex
	dir    string
	events []string
}

var (
	// ErrOpen means the control socket could not be opened/connected.
	ErrOpen = errors.New("hostapd: cannot open control socket")
	// ErrClosed means the connection has been closed.
	ErrClosed = errors.New("hostapd: connection closed")
	// ErrTimeout means no reply/event arrived within the deadline.
	ErrTimeout = errors.New("hostapd: timed out")
	// ErrRequest means hostapd returned an error for the request.
	ErrRequest = errors.New("hostapd: request failed")
)

// Open connects to the hostapd control socket at path, e.g.
// "/var/run/hostapd-wifi0/ath0".
func Open(path string) (*Conn, error) {
	if path == "" || len(path) >= 108 {
		return nil, ErrOpen
	}
	dir, err := os.MkdirTemp("/tmp", "wmesh-ctrl-")
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrOpen, err)
	}
	local := filepath.Join(dir, "socket")
	c, err := net.DialUnix("unixgram", &net.UnixAddr{Name: local, Net: "unixgram"}, &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		_ = os.Remove(local)
		_ = os.Remove(dir)
		return nil, fmt.Errorf("%w: %v", ErrOpen, err)
	}
	return &Conn{c: c, path: path, local: local, dir: dir}, nil
}

// Path returns the control-socket path this connection was opened with.
func (c *Conn) Path() string { return c.path }

// RawFd returns the underlying socket file descriptor via SyscallConn so it
// can be added to a ppoll set. The fd is valid only while the Conn is open.
func (c *Conn) RawFd() (int, error) {
	if c == nil {
		return -1, ErrClosed
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.c == nil {
		return -1, ErrClosed
	}
	raw, err := c.c.SyscallConn()
	if err != nil {
		return -1, err
	}
	fd := -1
	cerr := raw.Control(func(f uintptr) { fd = int(f) })
	if cerr != nil {
		return -1, cerr
	}
	return fd, nil
}

// Close releases the socket. Safe to call more than once.
func (c *Conn) Close() {
	if c != nil {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.c == nil {
			return
		}
		_ = c.c.Close()
		_ = os.Remove(c.local)
		_ = os.Remove(c.dir)
		c.c = nil
	}
}

// Request sends a command and returns hostapd's reply (trimmed). Unsolicited
// event datagrams that arrive while waiting are skipped. timeout bounds the wait.
func (c *Conn) Request(cmd string, timeout time.Duration) (string, error) {
	if c == nil {
		return "", ErrClosed
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.c == nil {
		return "", ErrClosed
	}
	if timeout <= 0 {
		timeout = 2 * time.Second
	}
	if err := c.c.SetDeadline(time.Now().Add(timeout)); err != nil {
		return "", ErrRequest
	}
	if _, err := c.c.Write([]byte(cmd)); err != nil {
		return "", ErrRequest
	}
	var buf [4096]byte
	for {
		n, err := c.c.Read(buf[:])
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				return "", ErrTimeout
			}
			return "", ErrRequest
		}
		if n > 0 && buf[0] == '<' {
			if len(c.events) < 32 {
				c.events = append(c.events, strings.TrimSpace(string(buf[:n])))
			}
			continue
		}
		return string(buf[:n]), nil
	}
}

// RequestOK sends a command that is expected to answer "OK".
func (c *Conn) RequestOK(cmd string, timeout time.Duration) error {
	r, err := c.Request(cmd, timeout)
	if err != nil {
		return err
	}
	if strings.TrimSpace(r) != "OK" {
		return fmt.Errorf("%w: command not acknowledged", ErrRequest)
	}
	return nil
}

// ReadIdentity reads this BSS's actual hostapd STATUS and GET_CONFIG. It does
// not change the AP and returns only identity/security metadata, never keys.
func (c *Conn) ReadIdentity(timeout time.Duration) (APIdentity, error) {
	status, err := c.Request("STATUS", timeout)
	if err != nil {
		return APIdentity{}, err
	}
	config, err := c.Request("GET_CONFIG", timeout)
	if err != nil {
		return APIdentity{}, err
	}
	return ParseAPIdentity(status, config, time.Now())
}

// Attach subscribes this connection to hostapd's unsolicited event stream.
func (c *Conn) Attach(timeout time.Duration) error { return c.RequestOK("ATTACH", timeout) }

// Detach unsubscribes from the event stream.
func (c *Conn) Detach(timeout time.Duration) error { return c.RequestOK("DETACH", timeout) }

// WaitEvent blocks until an event whose text contains substr arrives, or until
// deadline elapses. It requires a prior Attach and uses bounded socket reads so
// each wait slice can return to the Go scheduler.
func (c *Conn) WaitEvent(substr string, deadline time.Duration) (string, error) {
	if c == nil {
		return "", ErrClosed
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.c == nil {
		return "", ErrClosed
	}
	end := time.Now().Add(deadline)
	for len(c.events) > 0 {
		ev := c.events[0]
		c.events = c.events[1:]
		if strings.Contains(ev, substr) {
			return ev, nil
		}
	}
	var buf [4096]byte
	for {
		remain := time.Until(end)
		if remain <= 0 {
			return "", ErrTimeout
		}
		step := remain
		if step > 500*time.Millisecond {
			step = 500 * time.Millisecond
		}
		if err := c.c.SetReadDeadline(time.Now().Add(step)); err != nil {
			return "", ErrRequest
		}
		n, err := c.c.Read(buf[:])
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			return "", ErrRequest
		}
		ev := strings.TrimSpace(string(buf[:n]))
		if strings.Contains(ev, substr) {
			return ev, nil
		}
	}
}

// ChanSwitch issues a CSA (channel switch announcement) and waits for hostapd's
// AP-CSA-FINISHED event before returning, so the caller knows the switch actually
// completed instead of guessing with a sleep. tail is the chan_switch argument
// vector without the verb, e.g. ["5","2437","sec_channel_offset=1",
// "center_freq1=2447","bandwidth=40","ht"]. settle bounds the wait for the
// finished event. It attaches for the event stream and detaches on return.
//
// Waiting on the event is what makes a switch-then-revert reliable: a second CSA
// issued while the first is still in progress is what hostapd rejects, so the
// revert must not fire until AP-CSA-FINISHED for the forward switch has arrived.
func (c *Conn) ChanSwitch(tail []string, settle time.Duration) error {
	if c == nil {
		return ErrClosed
	}
	if err := c.Attach(2 * time.Second); err != nil {
		return err
	}
	defer c.Detach(time.Second)
	cmd := "CHAN_SWITCH " + strings.Join(tail, " ")
	if err := c.RequestOK(cmd, 2*time.Second); err != nil {
		return err
	}
	if settle <= 0 {
		settle = 5 * time.Second
	}
	if _, err := c.WaitEvent("AP-CSA-FINISHED", settle); err != nil {
		return errors.New("hostapd: CSA issued but AP-CSA-FINISHED not seen: " + err.Error())
	}
	return nil
}

// Stations returns the MAC addresses of the stations currently associated on
// this BSS, read via STA-FIRST/STA-NEXT. This is a direct topology input: who is
// connected to this radio right now.
func (c *Conn) Stations(timeout time.Duration) ([]string, error) {
	var macs []string
	seen := make(map[string]bool)
	r, err := c.Request("STA-FIRST", timeout)
	if err != nil {
		return nil, err
	}
	for {
		mac := firstLine(r)
		if mac == "" || strings.HasPrefix(mac, "FAIL") {
			break
		}
		if _, err := net.ParseMAC(mac); err != nil {
			return nil, ErrRequest
		}
		if seen[mac] || len(macs) >= 512 {
			return nil, ErrRequest
		}
		seen[mac] = true
		macs = append(macs, mac)
		r, err = c.Request("STA-NEXT "+mac, timeout)
		if err != nil {
			return macs, err
		}
	}
	return macs, nil
}

// firstLine returns the first line of s (hostapd station blocks lead with the
// MAC address on its own line).
func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return s
}
