//go:build linux

package backhaul

import (
	"strings"
	"testing"
)

func TestFormRejectsMultiAPWithoutFourAddr(t *testing.T) {
	_, err := Form(Config{IfName: "wmbhsta0", SSID: "wmesh-bh", SAEPassword: "deadbeef", MultiAPBackhaul: true}, 0)
	if err == nil || !strings.Contains(err.Error(), "requires 4addr") {
		t.Fatalf("want 4addr validation before device creation, got %v", err)
	}
}
