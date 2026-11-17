//go:build !linux

package main

// eventHub is a no-op on non-Linux platforms.
type eventHub struct{}

func openEventHub() (*eventHub, error)      { return &eventHub{}, nil }
func (h *eventHub) addToLoop(_ interface{}) {}
func (h *eventHub) close()                  {}
