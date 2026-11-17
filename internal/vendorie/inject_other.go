//go:build !linux

package vendorie

// Inject is a stub on non-Linux platforms. It returns ErrUnsupported.
func Inject(_ Commander, _ byte, _ [8]byte, _ Capabilities) error { return ErrUnsupported }

// Clear is a stub on non-Linux platforms. It returns ErrUnsupported.
func Clear(_ Commander) error { return ErrUnsupported }
