// t2-tcp-accept is a bounded TCP connect target for isolated hardware trials.
package main

import (
 "flag"
 "fmt"
 "net"
 "os"
 "time"
)
func main() {
 addr := flag.String("listen", "10.98.98.2:5206", "local endpoint")
 duration := flag.Duration("duration", 160*time.Second, "maximum lifetime")
 flag.Parse()
 if *addr != "10.98.98.2:5206" || *duration < time.Second || *duration > 3*time.Minute || flag.NArg() != 0 { os.Exit(2) }
 ln, err := net.Listen("tcp4", *addr)
 if err != nil { fmt.Fprintln(os.Stderr, err); os.Exit(1) }
 defer ln.Close()
 time.AfterFunc(*duration, func(){ _ = ln.Close() })
 fmt.Printf("ready=%s duration=%s\n", *addr, *duration)
 for {
  c, err := ln.Accept()
  if err != nil { return }
  _ = c.Close()
 }
}
