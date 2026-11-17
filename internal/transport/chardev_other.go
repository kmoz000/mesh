//go:build !linux

package transport

import "errors"

var ErrCharDevUnsupported = errors.New("transport: /dev/wmesh not supported on this platform")

type CharDev struct{}

func OpenCharDev() (*CharDev, error)              { return nil, ErrCharDevUnsupported }
func (c *CharDev) Recv([]byte) (int, Addr, error) { return 0, Addr{}, ErrCharDevUnsupported }
func (c *CharDev) Send([]byte, Addr) error        { return ErrCharDevUnsupported }
func (c *CharDev) Fd() int                        { return -1 }
func (c *CharDev) Close() error                   { return nil }
