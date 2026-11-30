//go:build !linux

package main

import "errors"

func wiredProbeGuard(string, bool) error { return errors.New("wired probe guard requires Linux") }
