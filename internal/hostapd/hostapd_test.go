//go:build linux

package hostapd

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestControlSocketRequestAndEvent(t *testing.T) {
	serverPath := filepath.Join(t.TempDir(), "hostapd.sock")
	server, err := syscall.Socket(syscall.AF_UNIX, syscall.SOCK_DGRAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(server)
	if err := syscall.Bind(server, &syscall.SockaddrUnix{Name: serverPath}); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		var buf [256]byte
		for i := 0; i < 3; i++ {
			n, peer, err := syscall.Recvfrom(server, buf[:], 0)
			if err != nil {
				done <- err
				return
			}
			switch string(buf[:n]) {
			case "PING":
				_ = syscall.Sendto(server, []byte("<3>CTRL-EVENT-NOISE"), 0, peer)
				err = syscall.Sendto(server, []byte("PONG\n"), 0, peer)
			case "ATTACH":
				err = syscall.Sendto(server, []byte("OK\n"), 0, peer)
				if err == nil {
					err = syscall.Sendto(server, []byte("<3>AP-CSA-FINISHED freq=5180"), 0, peer)
				}
			case "DETACH":
				err = syscall.Sendto(server, []byte("OK\n"), 0, peer)
			}
			if err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()

	c, err := Open(serverPath)
	if err != nil {
		t.Fatal(err)
	}
	local := c.local
	if got := c.Path(); got != serverPath {
		t.Fatalf("Path=%q want %q", got, serverPath)
	}
	reply, err := c.Request("PING", time.Second)
	if err != nil || reply != "PONG\n" {
		t.Fatalf("Request=(%q, %v), want PONG", reply, err)
	}
	if err := c.Attach(time.Second); err != nil {
		t.Fatal(err)
	}
	event, err := c.WaitEvent("AP-CSA-FINISHED", time.Second)
	if err != nil || event != "<3>AP-CSA-FINISHED freq=5180" {
		t.Fatalf("WaitEvent=(%q, %v)", event, err)
	}
	if err := c.Detach(time.Second); err != nil {
		t.Fatal(err)
	}
	c.Close()
	c.Close()
	if _, err := os.Stat(local); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("client socket still exists: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestClosedAndFirstLine(t *testing.T) {
	var c Conn
	if _, err := c.Request("PING", time.Millisecond); !errors.Is(err, ErrClosed) {
		t.Fatalf("Request error=%v want ErrClosed", err)
	}
	if got := firstLine(" aa:bb:cc:dd:ee:ff \nflags=x\n"); got != "aa:bb:cc:dd:ee:ff" {
		t.Fatalf("firstLine=%q", got)
	}
}
