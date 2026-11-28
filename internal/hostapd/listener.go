//go:build linux

package hostapd

import (
	"strings"
	"time"
)

// Listener is a persistent hostapd event subscription. It wraps a Conn that
// stays ATTACHed and dispatches received events to a typed EventHandler.
type Listener struct {
	conn    *Conn
	iface   string
	handler EventHandler
	fd      int
	buf     [4096]byte
}

// NewListener opens a Conn to socketPath, ATTACHes it for events, and returns
// a Listener that dispatches to handler. iface names the radio interface this
// listener belongs to (filled into every dispatched event).
func NewListener(socketPath string, iface string, handler EventHandler) (*Listener, error) {
	c, err := Open(socketPath)
	if err != nil {
		return nil, err
	}
	if err := c.Attach(2 * time.Second); err != nil {
		c.Close()
		return nil, err
	}
	fd, err := c.RawFd()
	if err != nil {
		_ = c.Detach(time.Second)
		c.Close()
		return nil, err
	}
	return &Listener{conn: c, iface: iface, handler: handler, fd: fd}, nil
}

// Fd returns the underlying socket file descriptor so it can be added to a
// ppoll set alongside AF_PACKET fds. The fd is valid for the lifetime of the
// Listener.
func (l *Listener) Fd() int { return l.fd }

// Dispatch performs one non-blocking read on the control socket. If a complete
// event line is present it is parsed and the appropriate EventHandler method is
// called. Returns nil when no data is ready (timeout) or after dispatching one
// event; returns an error only on socket failure.
func (l *Listener) Dispatch() error {
	l.conn.mu.Lock()
	defer l.conn.mu.Unlock()
	if l.conn.c == nil {
		return ErrClosed
	}

	// Drain any events stashed by Request while waiting for a reply.
	for len(l.conn.events) > 0 {
		ev := l.conn.events[0]
		l.conn.events = l.conn.events[1:]
		l.dispatch(ev)
	}

	// Short-deadline read: returns quickly when nothing is queued.
	if err := l.conn.c.SetReadDeadline(time.Now().Add(time.Millisecond)); err != nil {
		return ErrRequest
	}
	n, err := l.conn.c.Read(l.buf[:])
	if err != nil {
		if ne, ok := err.(interface{ Timeout() bool }); ok && ne.Timeout() {
			return nil
		}
		return ErrRequest
	}
	if n > 0 {
		l.dispatch(strings.TrimSpace(string(l.buf[:n])))
	}
	return nil
}

// dispatch parses a single event line and calls the matching handler method.
func (l *Listener) dispatch(line string) {
	body := stripPriority(line)
	switch {
	case strings.HasPrefix(body, EventStaConnected+" "):
		if ev, ok := ParseStaEvent(line); ok {
			ev.Iface = l.iface
			l.handler.OnStaConnect(ev)
		}
	case strings.HasPrefix(body, EventStaDisconnected+" "):
		if ev, ok := ParseStaEvent(line); ok {
			ev.Iface = l.iface
			l.handler.OnStaDisconnect(ev)
		}
	case strings.HasPrefix(body, EventBTMResponse+" "):
		if ev, ok := ParseBTMResponse(line); ok {
			ev.Iface = l.iface
			if handler, ok := l.handler.(interface{ OnBTMResponse(BTMResponseEvent) }); ok {
				handler.OnBTMResponse(ev)
			}
		}
	case strings.HasPrefix(body, EventCSAFinished):
		if ev, ok := ParseCSAEvent(line); ok {
			ev.Iface = l.iface
			l.handler.OnCSAFinished(ev)
		}
	case strings.HasPrefix(body, EventDFSRadar),
		strings.HasPrefix(body, EventDFSFinished),
		strings.HasPrefix(body, EventDFSNOP):
		if ev, ok := ParseDFSEvent(line); ok {
			ev.Iface = l.iface
			l.handler.OnDFS(ev)
		}
	}
}

// Close detaches from the event stream and closes the underlying Conn. A
// crashed hostapd cannot answer DETACH, so keep this bounded during refresh.
func (l *Listener) Close() error {
	_ = l.conn.Detach(100 * time.Millisecond)
	l.conn.Close()
	return nil
}
