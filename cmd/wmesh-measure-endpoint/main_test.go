package main

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestEndpointDuplexContract(t *testing.T) {
	const size = 1 << 20
	s := httptest.NewServer(endpoint("/probe.bin", size))
	defer s.Close()
	nonce := "00112233445566778899aabbccddeeff"
	upload, err := http.NewRequest(http.MethodPost, s.URL+"/probe.bin", bytes.NewReader(make([]byte, size)))
	if err != nil {
		t.Fatal(err)
	}
	upload.Header.Set("X-Wmesh-Nonce", nonce)
	ack, err := http.DefaultClient.Do(upload)
	if err != nil {
		t.Fatal(err)
	}
	ack.Body.Close()
	if ack.StatusCode != http.StatusNoContent || ack.Header.Get("X-Wmesh-Nonce") != nonce || ack.Header.Get("X-Wmesh-Received-Bytes") != fmt.Sprint(size) {
		t.Fatalf("bad receipt: %d %v", ack.StatusCode, ack.Header)
	}
	download, err := http.NewRequest(http.MethodGet, s.URL+"/probe.bin", nil)
	if err != nil {
		t.Fatal(err)
	}
	download.Header.Set("Range", fmt.Sprintf("bytes=0-%d", size-1))
	response, err := http.DefaultClient.Do(download)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	count, err := io.Copy(io.Discard, response.Body)
	if err != nil || response.StatusCode != http.StatusPartialContent || response.ContentLength != size || count != size {
		t.Fatalf("bad range response: %d %d %d %v", response.StatusCode, response.ContentLength, count, err)
	}
}

func TestEndpointRejectsUnmeasuredUpload(t *testing.T) {
	s := httptest.NewServer(endpoint("/probe.bin", 1<<20))
	defer s.Close()
	request, err := http.NewRequest(http.MethodPost, s.URL+"/probe.bin", bytes.NewReader([]byte("short")))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("X-Wmesh-Nonce", "00112233445566778899aabbccddeeff")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusBadRequest || response.Header.Get("X-Wmesh-Received-Bytes") != "" {
		t.Fatalf("short upload accepted: %d", response.StatusCode)
	}
}
