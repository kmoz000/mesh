// wmesh-measure-endpoint is an explicit LAN sink/source for measured parent trials.
// It must be run on a stable host reachable through every candidate parent.
package main

import (
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const minBytes, maxBytes = 1 << 20, 64 << 20

func main() {
	listen := flag.String("listen", "", "explicit LAN listen address, e.g. 192.0.2.1:8080")
	path := flag.String("path", "/probe.bin", "measurement URL path")
	n := flag.Uint("bytes", 4<<20, "exact transfer bytes (1-64 MiB)")
	flag.Parse()
	if *listen == "" || !strings.HasPrefix(*path, "/") || strings.ContainsAny(*path, "?#\r\n") || *n < minBytes || *n > maxBytes {
		log.Fatal("explicit -listen, safe -path, and -bytes in 1-64 MiB required")
	}
	srv := &http.Server{Addr: *listen, Handler: endpoint(*path, int64(*n)), ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, MaxHeaderBytes: 8 << 10}
	log.Fatal(srv.ListenAndServe())
}

func endpoint(path string, n int64) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != path {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		switch r.Method {
		case http.MethodPost:
			nonce := r.Header.Get("X-Wmesh-Nonce")
			decoded, err := hex.DecodeString(nonce)
			if err != nil || len(decoded) != 16 || r.ContentLength != n || len(r.TransferEncoding) != 0 {
				http.Error(w, "invalid upload", http.StatusBadRequest)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, n)
			got, err := io.Copy(io.Discard, r.Body)
			if err != nil || got != n {
				http.Error(w, "incomplete upload", http.StatusBadRequest)
				return
			}
			w.Header().Set("X-Wmesh-Nonce", nonce)
			w.Header().Set("X-Wmesh-Received-Bytes", strconv.FormatInt(got, 10))
			w.WriteHeader(http.StatusNoContent)
		case http.MethodGet:
			if r.Header.Get("Range") != fmt.Sprintf("bytes=0-%d", n-1) {
				http.Error(w, "invalid range", http.StatusRequestedRangeNotSatisfiable)
				return
			}
			w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-%d/%d", n-1, n))
			w.Header().Set("Content-Length", strconv.FormatInt(n, 10))
			w.Header().Set("Content-Type", "application/octet-stream")
			w.WriteHeader(http.StatusPartialContent)
			_, err := io.CopyN(w, zeroReader{}, n)
			if err != nil && !errors.Is(err, io.EOF) {
				return
			}
		default:
			w.Header().Set("Allow", "GET, POST")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) { clear(p); return len(p), nil }
