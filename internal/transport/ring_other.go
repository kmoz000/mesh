//go:build !linux

package transport

import "errors"

var ErrRingUnsupported = errors.New("transport: TPACKET_V3 ring not supported on this platform")

func OpenRing(string, uint16, int, int) (*Ring, error) { return nil, ErrRingUnsupported }
func (r *Ring) Recv([]byte) (int, Addr, error)         { return 0, Addr{}, ErrRingUnsupported }
func (r *Ring) Fd() int                                { return -1 }
func (r *Ring) Close() error                           { return nil }
