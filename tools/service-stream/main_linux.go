// One TCP connection, independent paced records in both directions.
// The client dials once; the server accepts once and closes its listener.
package main

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"hash/crc32"
	"io"
	"log"
	"net"
	"os"
	"syscall"
	"time"
	"unsafe"
)

const recordSize = 128

func record(direction byte, seq uint32, ns uint64) (r [recordSize]byte) {
	copy(r[:4], "WSS1")
	r[4] = direction
	binary.BigEndian.PutUint32(r[5:9], seq)
	binary.BigEndian.PutUint64(r[9:17], ns)
	for i := 17; i < len(r)-4; i++ {
		r[i] = byte(uint32(i)*17 + seq*7 + uint32(direction))
	}
	binary.BigEndian.PutUint32(r[len(r)-4:], crc32.ChecksumIEEE(r[:len(r)-4]))
	return
}

func snapshot(c *net.TCPConn, phase string) error {
	raw, err := c.SyscallConn()
	if err != nil {
		return err
	}
	var readErr error
	err = raw.Control(func(fd uintptr) {
		var st syscall.Stat_t
		if readErr = syscall.Fstat(int(fd), &st); readErr != nil {
			return
		}
		var info [104]byte
		n := uint32(len(info))
		_, _, errno := syscall.Syscall6(syscall.SYS_GETSOCKOPT, fd, syscall.IPPROTO_TCP, syscall.TCP_INFO, uintptr(unsafe.Pointer(&info[0])), uintptr(unsafe.Pointer(&n)), 0)
		if errno != 0 {
			readErr = errno
			return
		}
		if n < 104 {
			readErr = fmt.Errorf("short Linux TCP_INFO: %d", n)
			return
		}
		// linux/uapi/netinet tcp_info through tcpi_total_retrans.
		fmt.Printf("socket,%s,%d,%d,%s,%s,%d\n", phase, time.Now().UnixNano(), st.Ino, c.LocalAddr(), c.RemoteAddr(), binary.NativeEndian.Uint32(info[100:104]))
	})
	if err != nil {
		return err
	}
	return readErr
}

func transfer(c *net.TCPConn, own, other byte, count int, every time.Duration) error {
	defer c.Close()
	if err := c.SetDeadline(time.Now().Add(time.Duration(count)*every + 15*time.Second)); err != nil {
		return err
	}
	if err := snapshot(c, "start"); err != nil {
		return err
	}
	send := make(chan error, 1)
	go func() {
		timer := time.NewTicker(every)
		defer timer.Stop()
		for i := 1; i <= count; i++ {
			<-timer.C
			r := record(own, uint32(i), uint64(time.Now().UnixNano()))
			if n, err := c.Write(r[:]); err != nil || n != len(r) {
				send <- fmt.Errorf("seq %d write %d bytes: %v", i, n, err)
				return
			}
		}
		send <- c.CloseWrite()
	}()
	for i := 1; i <= count; i++ {
		var received [recordSize]byte
		if _, err := io.ReadFull(c, received[:]); err != nil {
			return fmt.Errorf("read seq %d: %w", i, err)
		}
		observed := time.Now().UnixNano()
		ns := binary.BigEndian.Uint64(received[9:17])
		want := record(other, uint32(i), ns)
		if !bytes.Equal(received[:], want[:]) {
			return fmt.Errorf("invalid record %d", i)
		}
		fmt.Printf("rx,%d,%d,%d\n", i, ns, observed)
	}
	if err := <-send; err != nil {
		return err
	}
	var extra [1]byte
	if n, err := c.Read(extra[:]); n != 0 || err != io.EOF {
		return fmt.Errorf("expected peer FIN after final record: %d %v", n, err)
	}
	return snapshot(c, "end")
}

func run() error {
	listen := flag.Bool("listen", false, "accept one session")
	source := flag.String("source", "", "client source IPv4:port")
	endpoint := flag.String("endpoint", "", "server IPv4:port")
	count := flag.Int("count", 280, "records per direction")
	every := flag.Duration("interval", 100*time.Millisecond, "per-direction send period")
	mark := flag.Bool("clock", false, "print local UTC Unix nanoseconds and exit")
	flag.Parse()
	if *mark {
		fmt.Println(time.Now().UnixNano())
		return nil
	}
	if *count < 1 || *count > 10000 || *every < 10*time.Millisecond || *every > time.Second {
		return fmt.Errorf("invalid record count or interval")
	}
	dst, err := net.ResolveTCPAddr("tcp4", *endpoint)
	if err != nil {
		return err
	}
	if *listen {
		l, err := net.ListenTCP("tcp4", dst)
		if err != nil {
			return err
		}
		defer l.Close()
		if err = l.SetDeadline(time.Now().Add(15 * time.Second)); err != nil {
			return err
		}
		c, err := l.AcceptTCP()
		if err != nil {
			return err
		}
		if err = l.Close(); err != nil {
			c.Close()
			return err
		}
		return transfer(c, 's', 'c', *count, *every)
	}
	local, err := net.ResolveTCPAddr("tcp4", *source)
	if err != nil {
		return err
	}
	if local.IP.To4() == nil || local.Port == 0 {
		return fmt.Errorf("client requires explicit source IPv4 and port")
	}
	dialer := net.Dialer{LocalAddr: local, Timeout: 3 * time.Second}
	c, err := dialer.Dial("tcp4", dst.String())
	if err != nil {
		return err
	}
	return transfer(c.(*net.TCPConn), 'c', 's', *count, *every)
}

func main() {
	log.SetOutput(os.Stderr)
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
