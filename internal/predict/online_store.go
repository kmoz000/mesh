package predict

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

const adaptStateVersion = 2

// AdaptState is a small, versioned output-head delta, not a replacement V2
// bundle. Its checksum detects accidental edits; local root compromise is out
// of scope and the source probe/event hashes must be retained separately.
type AdaptState struct {
	Version                 uint16                         `json:"version"`
	SchemaHash              string                         `json:"schema_hash"`
	BaseWeightsSHA256       string                         `json:"base_weights_sha256"`
	UpdateCount             uint64                         `json:"update_count"`
	LastOutcomeBoot         string                         `json:"last_outcome_boot"`
	LastOutcomeSequence     uint64                         `json:"last_outcome_sequence"`
	LastCommitUnixMs        int64                          `json:"last_commit_unix_ms"`
	DayStartUnix            int64                          `json:"day_start_unix"`
	WritesToday             uint16                         `json:"writes_today"`
	W3Delta                 [OutputSize][Hidden2Size]int16 `json:"w3_delta"`
	B3Delta                 [OutputSize]int16              `json:"b3_delta"`
	PreviousW3Delta         [OutputSize][Hidden2Size]int16 `json:"previous_w3_delta"`
	PreviousB3Delta         [OutputSize]int16              `json:"previous_b3_delta"`
	LastProbeSHA256         string                         `json:"last_probe_sha256"`
	LastEventSHA256         string                         `json:"last_event_sha256"`
	LastActionJournalSHA256 string                         `json:"last_action_journal_sha256"`
	Checksum                string                         `json:"checksum"`
}

type AdaptStore struct{ Path string }

func (s AdaptState) checksum() string {
	s.Checksum = ""
	b, _ := json.Marshal(s)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (s AdaptState) CanWrite(now time.Time, rollback bool) bool {
	day := now.UTC().Truncate(24 * time.Hour).Unix()
	if s.DayStartUnix != day {
		return true
	}
	limit := uint16(95)
	if rollback {
		limit = 96
	}
	return s.WritesToday < limit
}
func (s *AdaptState) CountWrite(now time.Time) {
	day := now.UTC().Truncate(24 * time.Hour).Unix()
	if s.DayStartUnix != day {
		s.DayStartUnix = day
		s.WritesToday = 0
	}
	s.WritesToday++
}

func (store *AdaptStore) Load(base [32]byte) (AdaptState, error) {
	if store == nil || store.Path == "" {
		return AdaptState{}, errors.New("predict: adaptation store path required")
	}
	if info, err := os.Lstat(store.Path); err == nil && !info.Mode().IsRegular() {
		return AdaptState{}, errors.New("predict: adaptation state must be regular, not a symlink")
	}
	f, err := os.Open(store.Path)
	if errors.Is(err, os.ErrNotExist) {
		return AdaptState{Version: adaptStateVersion, SchemaHash: fmt.Sprintf("%x", V2SchemaHash()), BaseWeightsSHA256: fmt.Sprintf("%x", base)}, nil
	}
	if err != nil {
		return AdaptState{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return AdaptState{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > 8192 || info.Mode().Perm()&0o077 != 0 {
		return AdaptState{}, errors.New("predict: unsafe adaptation state file")
	}
	data, err := io.ReadAll(io.LimitReader(f, 8193))
	if err != nil {
		return AdaptState{}, err
	}
	var state AdaptState
	if err := json.Unmarshal(data, &state); err != nil {
		return AdaptState{}, err
	}
	if state.Version != adaptStateVersion || state.SchemaHash != fmt.Sprintf("%x", V2SchemaHash()) || state.BaseWeightsSHA256 != fmt.Sprintf("%x", base) || state.Checksum != state.checksum() {
		return AdaptState{}, errors.New("predict: adaptation state integrity or base mismatch")
	}
	if state.WritesToday > 96 {
		return AdaptState{}, errors.New("predict: adaptation wear count invalid")
	}
	for i := range state.W3Delta {
		for _, v := range state.W3Delta[i] {
			if v > adaptDriftCap || v < -adaptDriftCap {
				return AdaptState{}, errors.New("predict: adaptation drift cap invalid")
			}
		}
		for _, v := range state.PreviousW3Delta[i] {
			if v > adaptDriftCap || v < -adaptDriftCap {
				return AdaptState{}, errors.New("predict: previous adaptation drift cap invalid")
			}
		}
	}
	for _, v := range state.B3Delta {
		if v > adaptDriftCap || v < -adaptDriftCap {
			return AdaptState{}, errors.New("predict: adaptation bias cap invalid")
		}
	}
	for _, v := range state.PreviousB3Delta {
		if v > adaptDriftCap || v < -adaptDriftCap {
			return AdaptState{}, errors.New("predict: previous adaptation bias cap invalid")
		}
	}
	return state, nil
}

func (store *AdaptStore) Save(state AdaptState) error {
	if store == nil || store.Path == "" {
		return errors.New("predict: adaptation store path required")
	}
	dir := filepath.Dir(store.Path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
		return errors.New("predict: unsafe adaptation directory permissions")
	}
	state.Checksum = state.checksum()
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if len(data) > 8192 {
		return errors.New("predict: adaptation state exceeds bound")
	}
	tmp, err := os.CreateTemp(dir, ".adapt-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, store.Path); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
