// t2-policy-connect records source-bound TCP connect outcomes for an isolated trial.
package main

import (
	"encoding/csv"
	"flag"
	"fmt"
	"net"
	"os"
	"strconv"
	"time"
)

func main() {
	source := flag.String("source", "", "local IPv4 source")
	dest := flag.String("dest", "", "destination IPv4:port")
	count := flag.Int("count", 1, "attempts")
	interval := flag.Duration("interval", 100*time.Millisecond, "start interval")
	timeout := flag.Duration("timeout", 80*time.Millisecond, "connect timeout")
	flag.Parse()
	ip := net.ParseIP(*source).To4()
	if ip == nil || *count < 1 || *count > 1500 || *interval < 50*time.Millisecond || *interval > time.Second ||
		*timeout < 20*time.Millisecond || *timeout > time.Second {
		fmt.Fprintln(os.Stderr, "invalid source or timing")
		os.Exit(2)
	}
	if _, _, err := net.SplitHostPort(*dest); err != nil {
		fmt.Fprintln(os.Stderr, "invalid destination:", err)
		os.Exit(2)
	}
	w := csv.NewWriter(os.Stdout)
	_ = w.Write([]string{"seq", "unix_ns", "elapsed_ms", "connect_ms", "ok", "error"})
	start := time.Now()
	for seq := 0; seq < *count; seq++ {
		when := start.Add(time.Duration(seq) * *interval)
		if delay := time.Until(when); delay > 0 {
			time.Sleep(delay)
		}
		began := time.Now()
		d := net.Dialer{LocalAddr: &net.TCPAddr{IP: ip}, Timeout: *timeout}
		conn, err := d.Dial("tcp4", *dest)
		ok := "1"
		msg := ""
		if err != nil {
			ok = "0"
			msg = err.Error()
		} else {
			_ = conn.Close()
		}
		_ = w.Write([]string{strconv.Itoa(seq), strconv.FormatInt(began.UnixNano(), 10),
			fmt.Sprintf("%.3f", float64(began.Sub(start).Microseconds())/1000),
			fmt.Sprintf("%.3f", float64(time.Since(began).Microseconds())/1000), ok, msg})
		w.Flush()
	}
	if err := w.Error(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
