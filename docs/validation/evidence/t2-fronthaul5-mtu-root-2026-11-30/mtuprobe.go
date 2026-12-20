package main

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"strconv"
	"syscall"
	"time"
	"unsafe"
)

var count = 65

const interval = 100 * time.Millisecond

func uptime() float64 {
	var ts syscall.Timespec
	_, _, e := syscall.Syscall(syscall.SYS_CLOCK_GETTIME, 7, uintptr(unsafe.Pointer(&ts)), 0)
	if e != 0 {
		panic(e)
	}
	return float64(ts.Sec) + float64(ts.Nsec)/1e9
}
func checksum(p []byte) uint16 {
	var s uint32
	for i := 0; i < len(p); i += 2 {
		s += uint32(binary.BigEndian.Uint16(p[i : i+2]))
	}
	for s>>16 != 0 {
		s = (s & 0xffff) + (s >> 16)
	}
	return ^uint16(s)
}

type sample struct {
	seq  int
	when time.Time
}

func run() error {
	src := net.IPAddr{IP: net.ParseIP("198.18.88.5")}
	dst := net.IPAddr{IP: net.ParseIP("198.18.88.4")}
	c, err := net.ListenIP("ip4:icmp", &src)
	if err != nil {
		return err
	}
	defer c.Close()
	frame := 64
	if len(os.Args) == 2 {
		mtu, e := strconv.Atoi(os.Args[1])
		if e != nil || (mtu != 1500 && mtu != 2200) {
			return fmt.Errorf("unapproved MTU")
		}
		frame = mtu - 20
		count = 3
		raw, e := c.SyscallConn()
		if e != nil {
			return e
		}
		var setErr error
		e = raw.Control(func(fd uintptr) {
			setErr = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IP, syscall.IP_MTU_DISCOVER, syscall.IP_PMTUDISC_DO)
		})
		if e != nil {
			return e
		}
		if setErr != nil {
			return setErr
		}
	}
	tag := make([]byte, 8)
	if _, err = rand.Read(tag); err != nil {
		return err
	}
	id := binary.BigEndian.Uint16(tag)
	first := time.Now().Add(20 * time.Millisecond)
	sent := make([]time.Time, count)
	boot := make([]float64, count)
	received := make([]time.Time, count)
	ch := make(chan sample, count*2)
	done := make(chan struct{})
	if err = c.SetReadDeadline(first.Add(time.Duration(count)*interval + 500*time.Millisecond)); err != nil {
		return err
	}
	go func() {
		defer close(done)
		p := make([]byte, 4096)
		for {
			n, from, e := c.ReadFromIP(p)
			now := time.Now()
			if e != nil {
				return
			}
			if n != frame || !from.IP.Equal(dst.IP) || p[0] != 0 || p[1] != 0 || binary.BigEndian.Uint16(p[4:6]) != id || string(p[8:16]) != string(tag) {
				continue
			}
			seq := int(binary.BigEndian.Uint16(p[6:8]))
			if seq < count {
				select {
				case ch <- sample{seq, now}:
				default:
				}
			}
		}
	}()
	for i := 0; i < count; i++ {
		time.Sleep(time.Until(first.Add(time.Duration(i) * interval)))
		p := make([]byte, frame)
		p[0] = 8
		binary.BigEndian.PutUint16(p[4:6], id)
		binary.BigEndian.PutUint16(p[6:8], uint16(i))
		copy(p[8:16], tag)
		binary.BigEndian.PutUint16(p[2:4], checksum(p))
		boot[i] = uptime()
		sent[i] = time.Now()
		if _, err = c.WriteToIP(p, &dst); err != nil {
			return err
		}
	}
	<-done
	close(ch)
	for v := range ch {
		if received[v.seq].IsZero() {
			received[v.seq] = v.when
		}
	}
	fmt.Println("seq,sent_boottime_s,scheduler_late_ms,rtt_ms")
	for i := 0; i < count; i++ {
		if len(os.Args) == 2 && received[i].IsZero() {
			return fmt.Errorf("no full %d-byte DF echo at sequence %d", frame+20, i)
		}
		rtt := ""
		if !received[i].IsZero() {
			rtt = fmt.Sprintf("%.3f", float64(received[i].Sub(sent[i]))/1e6)
		}
		fmt.Printf("%d,%.6f,%.3f,%s\n", i, boot[i], float64(sent[i].Sub(first.Add(time.Duration(i)*interval)))/1e6, rtt)
	}
	return nil
}
func main() {
	if e := run(); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
