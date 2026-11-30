//go:build linux

package main

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
	"time"

	"wantasticmesh/internal/predict"
)

const nativeStatusPath = "/var/run/cameshd-native-demand.json"
const nativeStatusTTLMS = 5000

type nativeStatus struct {
	Generation string                      `json:"publisher_id,omitempty"`
	State      string                      `json:"state"`
	Reason     string                      `json:"reason,omitempty"`
	Boot       string                      `json:"kernel_boot_id,omitempty"`
	Interface  string                      `json:"interface,omitempty"`
	Peer       string                      `json:"peer,omitempty"`
	Ifindex    int                         `json:"ifindex,omitempty"`
	Observed   float64                     `json:"observed_uptime_ms,omitempty"`
	Expires    float64                     `json:"expires_uptime_ms,omitempty"`
	Advisory   *predict.NativeDemandAdvice `json:"native_service_congestion_advisory,omitempty"`
}

type nativeStatusWriter struct {
	path       string
	peer       string
	generation string
	lock       *os.File
}

func openNativeStatus(path, peer string) (*nativeStatusWriter, error) {
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		return nil, fmt.Errorf("native status publisher lock: %w", err)
	}
	generation := rand.Text()
	if err = lock.Truncate(0); err == nil {
		_, err = lock.WriteAt([]byte(generation), 0)
	}
	if err != nil {
		lock.Close()
		return nil, err
	}
	if err = os.Remove(path); err != nil && !os.IsNotExist(err) {
		lock.Close()
		return nil, err
	}
	return &nativeStatusWriter{path: path, peer: peer, generation: generation, lock: lock}, nil
}

func (w *nativeStatusWriter) close() {
	_ = os.Remove(w.path)
	_ = w.lock.Close()
}

// Both the sampler and its gap path publish through this encoder. A gap
// immediately supersedes a prior warning. The file contains only the last row.
func (w *nativeStatusWriter) Encode(value any) error {
	s := nativeStatus{State: "unavailable", Peer: w.peer, Generation: w.generation}
	switch v := value.(type) {
	case predictSampleRow:
		s.Boot, s.Interface, s.Ifindex, s.Observed = v.Boot, v.Interface, v.Ifindex, v.Uptime
		s.Advisory = v.NativeDemand
		if s.Advisory != nil {
			s.State = "available"
		} else {
			s.Reason = "warming_or_unsupported"
		}
	case predict.SampleGap:
		s.Boot, s.Interface, s.Ifindex, s.Observed, s.Reason = v.Boot, v.Interface, v.Ifindex, v.Uptime, v.Reason
	default:
		return errors.New("unknown native status row")
	}
	s.Expires = s.Observed + nativeStatusTTLMS
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return writePrivateAtomic(w.path, append(data, '\n'))
}

func readNativeStatus(path string, out io.Writer) error {
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return err
	}
	uptime, _, err := kernelUptimeAt(time.Now())
	if err != nil {
		return err
	}
	s, err := freshNativeStatus(path, strings.TrimSpace(string(boot)), uptime)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(s)
}

func freshNativeStatus(path, boot string, uptime float64) (nativeStatus, error) {
	var s nativeStatus
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nativeStatus{State: "unavailable", Reason: "no_observation"}, nil
	}
	if err != nil {
		return s, err
	}
	if err = json.Unmarshal(data, &s); err != nil {
		return nativeStatus{}, err
	}
	if s.Generation == "" || s.Interface == "" || s.Peer == "" ||
		(s.State != "available" && s.State != "unavailable") ||
		(s.State == "available" && (s.Ifindex <= 0 || s.Advisory == nil || s.Advisory.Model == "" || s.Advisory.Profile == "" || s.Advisory.Validation == "")) ||
		(s.State == "unavailable" && (s.Advisory != nil || s.Reason == "")) {
		return nativeStatus{}, errors.New("incomplete native status")
	}
	if s.State == "available" {
		// JSON zero values are valid scores and valid no-warning decisions;
		// require field presence so a partial snapshot cannot imply either.
		var fields struct {
			Advisory struct {
				Score     *float64 `json:"decision_score"`
				Threshold *float64 `json:"warning_threshold"`
				Warning   *bool    `json:"warning"`
			} `json:"native_service_congestion_advisory"`
		}
		if err = json.Unmarshal(data, &fields); err != nil || fields.Advisory.Score == nil || fields.Advisory.Threshold == nil || fields.Advisory.Warning == nil {
			return nativeStatus{}, errors.New("incomplete native advisory decision")
		}
	}
	if s.Boot != boot || s.Observed <= 0 || uptime < s.Observed || uptime >= s.Expires || s.Expires != s.Observed+nativeStatusTTLMS || !nativePublisherActive(path, s.Generation) {
		s.Advisory = nil
		s.State = "unavailable"
		s.Reason = "expired"
	}
	return s, nil
}

// A killed or superseded publisher cannot supply fresh advice, even within
// the five-second TTL. Separate opens conflict under Linux flock.
func nativePublisherActive(path, generation string) bool {
	lock, err := os.OpenFile(path+".lock", os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return false
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_SH|syscall.LOCK_NB); !errors.Is(err, syscall.EWOULDBLOCK) {
		return false
	}
	data, err := io.ReadAll(io.LimitReader(lock, 128))
	return err == nil && string(data) == generation
}
