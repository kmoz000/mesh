//go:build !linux

package wmeshgenl

import "errors"

var ErrUnsupported = errors.New("wmeshgenl: unsupported platform")

type Client struct{}

type Event struct {
	Cmd     uint8
	Ifindex int
	MAC     [6]byte
	Frame   []byte
	EvType  uint8
}

func Open() (*Client, error)                           { return nil, ErrUnsupported }
func (c *Client) Close() error                         { return nil }
func (c *Client) Fd() int                              { return -1 }
func (c *Client) SendFrame(int, [6]byte, []byte) error { return ErrUnsupported }
func (c *Client) SubscribeEvents() error               { return ErrUnsupported }
func (c *Client) RecvEvent([]byte) (Event, error)      { return Event{}, ErrUnsupported }
