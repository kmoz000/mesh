// t2-backhaul6-echo is a bounded 1 KiB application echo target for a private T2 trial.
package main

import (
 "bytes"
 "fmt"
 "io"
 "net"
 "os"
 "time"
)

func main() {
 ln, err := net.Listen("tcp4", "10.98.98.2:5206")
 if err != nil { fmt.Fprintln(os.Stderr, err); os.Exit(1) }
 defer ln.Close()
 time.AfterFunc(330*time.Second, func(){ _ = ln.Close() })
 fmt.Println("echo listener ready 10.98.98.2:5206")
 for {
  c, err := ln.Accept()
  if err != nil { return }
  go func() {
   defer c.Close()
   a, ok := c.RemoteAddr().(*net.TCPAddr)
   if !ok || !a.IP.Equal(net.ParseIP("10.98.98.1")) { return }
   _ = c.SetDeadline(time.Now().Add(time.Second))
   buf := make([]byte, 1024)
   if _, err := io.ReadFull(c, buf); err != nil { return }
   if _, err := io.Copy(c, bytes.NewReader(buf)); err != nil { return }
  }()
 }
}
