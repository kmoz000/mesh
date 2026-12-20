package main

import (
	"fmt"
	"io"
	"net"
	"os"
	"time"
)

func main() {
	if len(os.Args) != 4 { fmt.Fprintln(os.Stderr, "usage: source-tcp SOURCE TARGET HOST"); os.Exit(2) }
	local := net.ParseIP(os.Args[1]).To4()
	if local == nil { os.Exit(2) }
	d := net.Dialer{LocalAddr: &net.TCPAddr{IP: local}, Timeout: 2*time.Second}
	c, err := d.Dial("tcp4", os.Args[2]); if err != nil { fmt.Fprintln(os.Stderr, err); os.Exit(1) }
	defer c.Close(); _ = c.SetDeadline(time.Now().Add(3*time.Second))
	_, err = fmt.Fprintf(c, "GET / HTTP/1.0\r\nHost: %s\r\nConnection: close\r\n\r\n", os.Args[3]); if err != nil { fmt.Fprintln(os.Stderr, err); os.Exit(1) }
	buf := make([]byte, 16); n, err := c.Read(buf)
	if err != nil && err != io.EOF { fmt.Fprintln(os.Stderr, err); os.Exit(1) }
	fmt.Printf("local=%s remote=%s bytes=%d prefix=%q\n", c.LocalAddr(), c.RemoteAddr(), n, buf[:n])
	if n < 12 || string(buf[:5]) != "HTTP/" { os.Exit(1) }
}
