//go:build !linux

package vendorie

import "testing"

func TestInjectStub(t *testing.T) {
	err := Inject(nil, RoleController, [8]byte{}, Capabilities{})
	if err != ErrUnsupported {
		t.Fatalf("Inject = %v, want ErrUnsupported", err)
	}
}

func TestClearStub(t *testing.T) {
	err := Clear(nil)
	if err != ErrUnsupported {
		t.Fatalf("Clear = %v, want ErrUnsupported", err)
	}
}
