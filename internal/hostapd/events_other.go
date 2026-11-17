//go:build !linux

package hostapd

import "errors"

// Listener is not supported on non-Linux platforms.
type Listener struct{}

// NewListener is not supported on non-Linux platforms.
func NewListener(socketPath string, iface string, handler EventHandler) (*Listener, error) {
	return nil, errors.ErrUnsupported
}

// Fd is not supported on non-Linux platforms.
func (l *Listener) Fd() int { return -1 }

// Dispatch is not supported on non-Linux platforms.
func (l *Listener) Dispatch() error { return errors.ErrUnsupported }

// Close is not supported on non-Linux platforms.
func (l *Listener) Close() error { return nil }
