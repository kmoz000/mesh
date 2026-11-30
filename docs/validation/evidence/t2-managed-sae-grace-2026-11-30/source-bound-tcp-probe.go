package main

import (
	"encoding/csv"
	"flag"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

func main() {
	var output, source, target string
	var duration, interval, deadline time.Duration
	flag.StringVar(&output, "output", "", "CSV destination")
	flag.StringVar(&source, "source", "198.18.88.2", "source address")
	flag.StringVar(&target, "target", "198.18.88.1:5201", "target TCP endpoint")
	flag.DurationVar(&duration, "duration", 25*time.Second, "bounded duration")
	flag.DurationVar(&interval, "interval", 100*time.Millisecond, "sample interval")
	flag.DurationVar(&deadline, "deadline", 80*time.Millisecond, "connect deadline")
	flag.Parse()
	if output == "" || net.ParseIP(source) == nil || duration <= 0 || duration > time.Minute || interval < 50*time.Millisecond || deadline <= 0 || deadline >= interval {
		panic("invalid arguments")
	}
	f, err := os.OpenFile(output, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		panic(err)
	}
	defer f.Close()
	w := csv.NewWriter(f)
	_ = w.Write([]string{"seq", "unix_ns", "scheduled_ms", "start_late_ms", "connect_ms", "ok", "error"})
	w.Flush()
	dialer := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP(source)}, Timeout: deadline}
	start := time.Now()
	n := int(duration / interval)
	for i := 0; i < n; i++ {
		due := start.Add(time.Duration(i) * interval)
		if wait := time.Until(due); wait > 0 {
			time.Sleep(wait)
		}
		begin := time.Now()
		conn, e := dialer.Dial("tcp", target)
		ms := time.Since(begin).Seconds() * 1000
		ok := "0"
		detail := ""
		if e == nil {
			ok = "1"
			_ = conn.Close()
		} else {
			detail = strings.ReplaceAll(e.Error(), ",", ";")
		}
		_ = w.Write([]string{strconv.Itoa(i), strconv.FormatInt(begin.UnixNano(), 10), fmt.Sprintf("%.3f", due.Sub(start).Seconds()*1000), fmt.Sprintf("%.3f", begin.Sub(due).Seconds()*1000), fmt.Sprintf("%.3f", ms), ok, detail})
		w.Flush()
	}
	if e := w.Error(); e != nil {
		panic(e)
	}
}
