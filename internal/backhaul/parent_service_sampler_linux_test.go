//go:build linux

package backhaul

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testParentSampler(t *testing.T, handler http.HandlerFunc) (*LinuxParentServiceSampler, *ParentAssociation, *int, *int) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			uploadResponse(w, r)
			return
		}
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	a := oldParent
	s, err := NewLinuxParentServiceSampler("192.0.2.10", "192.0.2.1", "mesh0", 8080, "/probe.bin", MinParentSampleBytes, func(context.Context) (ParentAssociation, error) { return a, nil })
	if err != nil {
		t.Fatal(err)
	}
	s.networkState = func(context.Context, string) (ParentNetworkState, error) {
		return ParentNetworkState{Interface: "mesh0", Addresses: []string{"192.0.2.10/24"}}, nil
	}
	routeCalls := 0
	s.route = func(context.Context) (string, error) {
		routeCalls++
		return "192.0.2.1 via 192.0.2.254 dev mesh0 src 192.0.2.10\n", nil
	}
	dialCalls := 0
	s.dial = func(ctx context.Context, source, destination netip.Addr, port uint16) (net.Conn, error) {
		dialCalls++
		if source.String() != "192.0.2.10" || destination.String() != "192.0.2.1" || port != 8080 {
			t.Errorf("not source bound: %s %s %d", source, destination, port)
		}
		return (&net.Dialer{}).DialContext(ctx, "tcp", strings.TrimPrefix(server.URL, "http://"))
	}
	return s, &a, &routeCalls, &dialCalls
}

func rangeResponse(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet || r.URL.Path != "/probe.bin" || r.Header.Get("Range") != fmt.Sprintf("bytes=0-%d", MinParentSampleBytes-1) || r.Header.Get("Cache-Control") != "no-store" {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-%d/%d", MinParentSampleBytes-1, MinParentSampleBytes))
	w.Header().Set("Content-Length", fmt.Sprint(MinParentSampleBytes))
	w.WriteHeader(http.StatusPartialContent)
	_, _ = w.Write(make([]byte, MinParentSampleBytes))
}

func uploadResponse(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/probe.bin" || r.ContentLength != int64(MinParentSampleBytes) ||
		r.Header.Get("Cache-Control") != "no-store" || len(r.Header.Get("X-Wmesh-Nonce")) != 32 {
		http.Error(w, "invalid upload", http.StatusBadRequest)
		return
	}
	if n, err := io.Copy(io.Discard, r.Body); err != nil || n != int64(MinParentSampleBytes) {
		http.Error(w, "short upload", http.StatusBadRequest)
		return
	}
	w.Header().Set("X-Wmesh-Nonce", r.Header.Get("X-Wmesh-Nonce"))
	w.Header().Set("X-Wmesh-Received-Bytes", fmt.Sprint(MinParentSampleBytes))
	w.WriteHeader(http.StatusNoContent)
}

func TestParentServiceSamplerSourceBoundAndAttested(t *testing.T) {
	var requests atomic.Int32
	s, a, routes, dials := testParentSampler(t, func(w http.ResponseWriter, r *http.Request) { requests.Add(1); rangeResponse(w, r) })
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	got, err := s.Sample(ctx, *a)
	if err != nil || got.UploadBps == 0 || got.DownloadBps == 0 || got.RTT <= 0 || got.UploadConnect <= 0 {
		t.Fatalf("sample=%+v err=%v", got, err)
	}
	if *routes != 3 || *dials != 2 {
		t.Fatalf("route checks=%d dials=%d", *routes, *dials)
	}
	if _, err := s.Sample(ctx, *a); err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 2 || *routes != 6 || *dials != 4 {
		t.Fatalf("repeated sample changed endpoint or proof count: requests=%d routes=%d dials=%d", requests.Load(), *routes, *dials)
	}
}

func TestParentServiceSamplerDefaultDialBindsLocalAddress(t *testing.T) {
	remote := make(chan string, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err == nil {
			remote <- host
		}
		if r.Method == http.MethodPost {
			uploadResponse(w, r)
		} else {
			rangeResponse(w, r)
		}
	}))
	defer server.Close()
	_, portText, err := net.SplitHostPort(strings.TrimPrefix(server.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}
	s, a, _, _ := testParentSampler(t, rangeResponse)
	s.source = netip.MustParseAddr("127.0.0.2")
	s.destination = netip.MustParseAddr("127.0.0.1")
	s.port = uint16(port)
	s.dial = nil
	s.networkState = func(context.Context, string) (ParentNetworkState, error) {
		return ParentNetworkState{Interface: "lo", Addresses: []string{"127.0.0.2/8"}}, nil
	}
	s.ifname = "lo"
	s.route = func(context.Context) (string, error) { return "127.0.0.1 dev lo src 127.0.0.2\n", nil }
	if _, err := s.Sample(context.Background(), *a); err != nil {
		t.Fatal(err)
	}
	select {
	case host := <-remote:
		if host != "127.0.0.2" {
			t.Fatalf("TCP source = %s", host)
		}
	default:
		t.Fatal("server did not observe connection")
	}
}

func TestParentServiceSamplerRejectsUnattributableOrPartialMeasurement(t *testing.T) {
	for _, tc := range []struct {
		name    string
		handler http.HandlerFunc
	}{
		{"redirect", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "http://example.org/", http.StatusFound)
		}},
		{"full response", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", fmt.Sprint(MinParentSampleBytes))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(make([]byte, MinParentSampleBytes))
		}},
		{"short body", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-%d/%d", MinParentSampleBytes-1, MinParentSampleBytes))
			w.Header().Set("Content-Length", fmt.Sprint(MinParentSampleBytes))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(make([]byte, 100))
		}},
		{"wrong length", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-%d/%d", MinParentSampleBytes-1, MinParentSampleBytes))
			w.Header().Set("Content-Length", fmt.Sprint(MinParentSampleBytes-1))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(make([]byte, MinParentSampleBytes-1))
		}},
		{"wrong range", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes 1-%d/%d", MinParentSampleBytes, MinParentSampleBytes+1))
			w.Header().Set("Content-Length", fmt.Sprint(MinParentSampleBytes))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(make([]byte, MinParentSampleBytes))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, a, _, _ := testParentSampler(t, tc.handler)
			if _, err := s.Sample(context.Background(), *a); err == nil {
				t.Fatal("invalid response accepted")
			}
		})
	}
	s, a, routes, dials := testParentSampler(t, rangeResponse)
	wrong := *a
	wrong.BSSID[5] ^= 1
	if _, err := s.Sample(context.Background(), wrong); err == nil || *dials != 0 || *routes != 0 {
		t.Fatalf("wrong association accepted: %v", err)
	}
	s, a, routes, dials = testParentSampler(t, rangeResponse)
	s.networkState = func(context.Context, string) (ParentNetworkState, error) {
		return ParentNetworkState{Interface: "mesh0", BridgeMaster: "br-lan", Addresses: []string{"192.0.2.10/24"}}, nil
	}
	if _, err := s.Sample(context.Background(), *a); err == nil || *dials != 0 || *routes != 1 {
		t.Fatalf("bridged path accepted: %v", err)
	}
	s, a, routes, dials = testParentSampler(t, rangeResponse)
	s.route = func(context.Context) (string, error) {
		*routes++
		if *routes == 2 {
			return "192.0.2.1 dev eth0 src 192.0.2.10\n", nil
		}
		return "192.0.2.1 dev mesh0 src 192.0.2.10\n", nil
	}
	if _, err := s.Sample(context.Background(), *a); err == nil || *dials != 1 || *routes != 2 {
		t.Fatalf("post-transfer route change accepted: %v", err)
	}
	s, a, _, dials = testParentSampler(t, rangeResponse)
	observes := 0
	s.observe = func(context.Context) (ParentAssociation, error) {
		observes++
		if observes == 2 {
			return wrong, nil
		}
		return *a, nil
	}
	if _, err := s.Sample(context.Background(), *a); err == nil || *dials != 1 {
		t.Fatalf("post-transfer BSSID change accepted: %v", err)
	}
}

func TestParentServiceSamplerRequiresFullUploadReceipt(t *testing.T) {
	for _, tc := range []struct {
		name  string
		serve http.HandlerFunc
	}{
		{"missing receipt", func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			w.WriteHeader(http.StatusNoContent)
		}},
		{"wrong count", func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			w.Header().Set("X-Wmesh-Nonce", r.Header.Get("X-Wmesh-Nonce"))
			w.Header().Set("X-Wmesh-Received-Bytes", "100")
			w.WriteHeader(http.StatusNoContent)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(tc.serve)
			defer server.Close()
			s, a, _, _ := testParentSampler(t, rangeResponse)
			s.dial = func(ctx context.Context, _, _ netip.Addr, _ uint16) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "tcp", strings.TrimPrefix(server.URL, "http://"))
			}
			if _, err := s.Sample(context.Background(), *a); err == nil {
				t.Fatal("invalid upload receipt accepted")
			}
		})
	}
}

func TestParentServiceSamplerConfigAndDeadline(t *testing.T) {
	observe := func(context.Context) (ParentAssociation, error) { return oldParent, nil }
	for _, n := range []uint32{0, MinParentSampleBytes - 1, MaxParentSampleBytes + 1} {
		if _, err := NewLinuxParentServiceSampler("192.0.2.10", "192.0.2.1", "mesh0", 8080, "/probe.bin", n, observe); err == nil {
			t.Fatalf("unsafe byte count %d accepted", n)
		}
	}
	for _, n := range []uint32{MinParentSampleBytes, 4 << 20, MaxParentSampleBytes} {
		s, err := NewLinuxParentServiceSampler("192.0.2.10", "192.0.2.1", "mesh0", 8080, "/probe.bin", n, observe)
		if err != nil || s.bytes != n {
			t.Fatalf("byte count %d rejected: %v", n, err)
		}
	}
	for _, tc := range []struct {
		src, dst, ifname, path string
		port                   uint16
	}{
		{"0.0.0.0", "192.0.2.1", "mesh0", "/probe", 8080},
		{"192.0.2.10", "192.0.2.10", "mesh0", "/probe", 8080},
		{"192.0.2.10", "192.0.2.1", "", "/probe", 8080},
		{"192.0.2.10", "192.0.2.1", "mesh0", "http://other/", 8080},
		{"192.0.2.10", "192.0.2.1", "mesh0", "/probe", 0},
	} {
		if _, err := NewLinuxParentServiceSampler(tc.src, tc.dst, tc.ifname, tc.port, tc.path, MinParentSampleBytes, func(context.Context) (ParentAssociation, error) { return oldParent, nil }); err == nil {
			t.Fatalf("invalid config accepted: %+v", tc)
		}
	}
	s, a, _, dials := testParentSampler(t, rangeResponse)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.Sample(ctx, *a); err == nil || *dials != 0 {
		t.Fatalf("canceled sample reached endpoint: %v", err)
	}
	if s.bytes != MinParentSampleBytes {
		t.Fatal(fmt.Sprintf("unexpected byte count %d", s.bytes))
	}
}

func TestParentReadinessConnect(t *testing.T) {
	for _, tc := range []struct {
		name  string
		post  int
		ok    bool
		dials int
	}{
		{"verified", 0, true, 1}, {"association changed", 1, false, 1}, {"route changed", 2, false, 1}, {"missing source", 3, false, 0}, {"bridge changed", 4, false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, a, _, _ := testParentSampler(t, rangeResponse)
			reads := 0
			s.observe = func(context.Context) (ParentAssociation, error) {
				reads++
				b := *a
				if tc.post == 1 && reads == 2 {
					b.BSSID[5]++
				}
				return b, nil
			}
			netstate := s.networkState
			s.networkState = func(ctx context.Context, name string) (ParentNetworkState, error) {
				state, err := netstate(ctx, name)
				if tc.post == 3 {
					state.Addresses = nil
				}
				if tc.post == 4 && reads == 2 {
					state.BridgeMaster = "br-test"
				}
				return state, err
			}
			route := s.route
			s.route = func(ctx context.Context) (string, error) {
				if tc.post == 2 && reads == 2 {
					return "192.0.2.1 dev eth0 src 192.0.2.10", nil
				}
				return route(ctx)
			}
			dials := 0
			s.dial = func(ctx context.Context, src, dst netip.Addr, port uint16) (net.Conn, error) {
				dials++
				if src != s.source || dst != s.destination || port != s.port {
					t.Fatal("wrong dial tuple")
				}
				conn, peer := net.Pipe()
				t.Cleanup(func() { peer.Close() })
				// Writing even one byte would block this handshake-only call.
				conn.SetWriteDeadline(time.Now().Add(200 * time.Millisecond))
				return conn, nil
			}
			got, err := s.SampleConnect(context.Background(), *a, "")
			if (err == nil) != tc.ok || (got > 0) != tc.ok || dials != tc.dials {
				t.Fatalf("connect %s err %v dials %d", got, err, dials)
			}
		})
	}
}
