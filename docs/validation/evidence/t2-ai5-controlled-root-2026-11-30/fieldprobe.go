package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

const clientIP = "198.18.88.5"
const target = "198.18.88.4:5202"
const timeout = 80 * time.Millisecond
const period = 100 * time.Millisecond

func kernelMS() float64 {
	raw, err := os.ReadFile("/proc/uptime")
	if err != nil {
		panic(err)
	}
	value, err := strconv.ParseFloat(strings.Fields(string(raw))[0], 64)
	if err != nil {
		panic(err)
	}
	return value * 1000
}

func serve() error {
	listener, err := net.Listen("tcp4", target)
	if err != nil {
		return err
	}
	defer listener.Close()
	fmt.Println("echo listener ready", target)
	for {
		conn, err := listener.Accept()
		if err != nil {
			return err
		}
		go func() {
			defer conn.Close()
			if conn.RemoteAddr().(*net.TCPAddr).IP.String() != clientIP {
				return
			}
			conn.SetDeadline(time.Now().Add(time.Second))
			data := make([]byte, 1024)
			if _, err := io.ReadFull(conn, data); err == nil {
				conn.Write(data)
			}
		}()
	}
}

func run(count int) error {
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return err
	}
	out := json.NewEncoder(os.Stdout)
	delay := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP(clientIP)}, Timeout: timeout}
	start := time.Now()
	for seq := 0; seq < count; seq++ {
		due := start.Add(time.Duration(seq) * period)
		time.Sleep(time.Until(due))
		began := time.Now()
		uptime := kernelMS()
		deadline := began.Add(timeout)
		delay.Deadline = deadline
		conn, err := delay.Dial("tcp4", target)
		connected := err == nil
		echo := false
		dialed := time.Now()
		port := 0
		responseBytes := 0
		if connected {
			port = conn.LocalAddr().(*net.TCPAddr).Port
			conn.SetDeadline(deadline)
			request := bytes.Repeat([]byte{0x5a}, 1024)
			binary.BigEndian.PutUint64(request[:8], uint64(seq))
			response := make([]byte, len(request))
			_, err = conn.Write(request)
			if err == nil {
				responseBytes, err = io.ReadFull(conn, response)
			}
			echo = err == nil && bytes.Equal(request, response)
			conn.Close()
		}
		done := time.Now()
		msg := ""
		if err != nil {
			msg = err.Error()
		}
		record := map[string]any{"seq": seq, "kernel_boot_id": strings.TrimSpace(string(boot)), "unix_ns": began.UnixNano(), "end_unix_ns": done.UnixNano(), "uptime_ms": uptime, "uptime_error_ms": 10, "scheduled_unix_ns": due.UnixNano(), "scheduler_late_ms": began.Sub(due).Seconds() * 1000, "source": clientIP, "source_port": port, "destination": target, "interface": "cawlan5", "netns": "cawcli5", "deadline_ms": timeout.Milliseconds(), "connect_ms": dialed.Sub(began).Seconds() * 1000, "elapsed_ms": done.Sub(began).Seconds() * 1000, "connected": connected, "echo_ok": echo, "reply_bytes": responseBytes, "error": msg}
		if err := out.Encode(record); err != nil {
			return err
		}
	}
	return nil
}

func main() {
	var err error
	if len(os.Args) == 2 && os.Args[1] == "server" {
		err = serve()
	} else if len(os.Args) == 3 && os.Args[1] == "client" {
		n, e := strconv.Atoi(os.Args[2])
		if e != nil || n < 1 || n > 3000 {
			os.Exit(2)
		}
		err = run(n)
	} else {
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
