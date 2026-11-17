//go:build !linux

package steering

// Steer is a stub for non-Linux platforms where hostapd is not available.
func Steer(_ any, _ Request) error {
	return ErrUnsupported
}
