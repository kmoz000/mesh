package predict

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
)

// SchemaV2Descriptor is the canonical UTF-8 schema identifier. Its bytes,
// including LF line endings, are part of the bundle format. A formula change
// requires a new version and hash rather than silently reusing old weights.
const SchemaV2Descriptor = "wmesh-predict-feature-schema-v2\n" +
	"q8.8;27 inputs;rate-unit=100kbps;rate-domain=uint32;missing=128;presence=256-or-0\n" +
	"0:rssi=(dbm+30)/70;1:rssi-delta=/30;2:rssi-ewm=77/256;3:rssi-variance=/49\n" +
	"4:tx-retry=delta/packets;5:tx-fail=delta/packets;6:rx-retry=128-unavailable\n" +
	"7:tx-rate=octave32;8:tx-rate-delta=(cur-prev)*256/max(cur,prev,1);9:rx-rate=octave32\n" +
	"octave32:x=uint64(rate)+1;n=floor-log2(x);base=1<<n;frac=floor((x-base)*256/base);out=floor((n*256+frac)/32)\n" +
	"10:inactive-ms=/10000;11:tx-byte-rate=/1GBps;12:rx-byte-rate=/1GBps\n" +
	"13:tx-duration=delta-us/elapsed-us;14:rx-duration=delta-us/elapsed-us\n" +
	"15:survey-noise=(dbm+60)/50;16:busy=raw/255\n" +
	"17:has-tx-rate;18:has-rx-rate;19:has-tx-duration;20:has-rx-duration;21:has-survey\n" +
	"22:has-tx-packets-both-ends;23:has-tx-retries-both-ends;24:has-tx-failed-both-ends;25:has-tx-bytes-both-ends;26:has-rx-bytes-both-ends\n" +
	"value-clamp=[-256,256]-for-signed,[0,256]-for-positive;division=integer-truncate-toward-zero\n" +
	"rate-missing=128;rate-delta-missing=128;duration-missing=128;survey-missing=128\n" +
	"retry-or-fail-missing-required-counter-at-either-end=128;byte-rate-missing-counter-at-either-end=128\n" +
	"delta-ms-zero=2000;tx-ratio-denominator-min-packets=11;rssi-variance-window=8\n" +
	"counter-delta=uint32-wrap-if-backward-over-2^31;bytes=width-aware-32-or-64\n" +
	"window=restart-on-generation-or-counter-reset-or-width-change;hidden=16,8;outputs=3\n"

const (
	v2BundleVersion = 2
	v2HeaderLen     = 80
	v2WeightCount   = Hidden1Size*V2InputSize + Hidden1Size + Hidden2Size*Hidden1Size + Hidden2Size + OutputSize*Hidden2Size + OutputSize
	v2WeightBytes   = v2WeightCount * 2
)

// ModelBundle carries a verified schema tag. V2Weights has no inference API
// and is intentionally never passed to the production V1 predictor.
type ModelBundle struct {
	ServiceAdvisory bool // explicit V2 service-outcome purpose, distinct from the RF/rule model
	Version         uint16
	SchemaHash      [32]byte
	V1              *MLP
	V2Weights       []byte
}

func V2SchemaHash() [32]byte { return sha256.Sum256([]byte(SchemaV2Descriptor)) }

// BundleWeightsV2 packages separately trained V2 weights for shadow tooling.
// Packaging does not qualify the model for actuation.
func BundleWeightsV2(raw []byte) ([]byte, error) {
	if len(raw) != v2WeightBytes {
		return nil, fmt.Errorf("predict: v2 weights are %d bytes, want %d", len(raw), v2WeightBytes)
	}
	data := make([]byte, v2HeaderLen+v2WeightBytes)
	copy(data[:8], bundleMagic[:])
	binary.LittleEndian.PutUint16(data[8:10], v2BundleVersion)
	binary.LittleEndian.PutUint16(data[10:12], V2InputSize)
	binary.LittleEndian.PutUint16(data[12:14], v2WeightCount)
	hash := V2SchemaHash()
	copy(data[16:48], hash[:])
	digest := sha256.Sum256(raw)
	copy(data[48:80], digest[:])
	copy(data[80:], raw)
	return data, nil
}

// ParseModelBundle verifies both versions and returns an explicit schema tag.
// V2 is metadata and bytes only; the live predictor consumes only V1.
func ParseModelBundle(data []byte) (*ModelBundle, error) {
	if len(data) < 16 || string(data[:8]) != string(bundleMagic[:]) {
		return nil, errors.New("predict: invalid model bundle magic")
	}
	version := binary.LittleEndian.Uint16(data[8:10])
	switch version {
	case bundleVersion:
		if len(data) != bundleFileLen || binary.LittleEndian.Uint16(data[10:12]) != InputSize || binary.LittleEndian.Uint16(data[12:14]) != totalWeights || binary.LittleEndian.Uint16(data[14:16]) != 0 {
			return nil, errors.New("predict: invalid v1 model layout")
		}
		digest := sha256.Sum256(data[bundleHeaderLen:])
		if string(data[16:48]) != string(digest[:]) {
			return nil, errors.New("predict: v1 checksum mismatch")
		}
		return &ModelBundle{Version: bundleVersion, V1: decodeWeights(data[bundleHeaderLen:])}, nil
	case v2BundleVersion:
		if len(data) != v2HeaderLen+v2WeightBytes || binary.LittleEndian.Uint16(data[10:12]) != V2InputSize || binary.LittleEndian.Uint16(data[12:14]) != v2WeightCount || binary.LittleEndian.Uint16(data[14:16]) > 1 {
			return nil, errors.New("predict: invalid v2 model layout")
		}
		hash := V2SchemaHash()
		if string(data[16:48]) != string(hash[:]) {
			return nil, errors.New("predict: unknown v2 feature schema")
		}
		digest := sha256.Sum256(data[v2HeaderLen:])
		if string(data[48:80]) != string(digest[:]) {
			return nil, errors.New("predict: v2 checksum mismatch")
		}
		// The first field-fitted service head predates the typed bundle header.
		// Recognize its immutable payload even when the file is renamed.
		service := binary.LittleEndian.Uint16(data[14:16]) == 1 || fmt.Sprintf("%x", digest) == "293ebaa571b75aa69e741f79cc7f53198d0ac4b9fa1bf9bd446ee0ae85bee421"
		return &ModelBundle{Version: v2BundleVersion, ServiceAdvisory: service, SchemaHash: hash, V2Weights: append([]byte(nil), data[v2HeaderLen:]...)}, nil
	default:
		return nil, fmt.Errorf("predict: unsupported model bundle version %d", version)
	}
}

// LoadModelBundle applies the deployment file checks before parsing. The
// daemon's existing LoadVerifiedWeights continues to accept V1 only.
func LoadModelBundle(path string) (*ModelBundle, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("predict: open model bundle: %w", err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || (info.Size() != bundleFileLen && info.Size() != v2HeaderLen+v2WeightBytes) {
		return nil, errors.New("predict: invalid bundle file size or type")
	}
	if info.Mode().Perm()&0o022 != 0 {
		return nil, errors.New("predict: model bundle must not be group or world writable")
	}
	data := make([]byte, info.Size())
	if _, err := io.ReadFull(f, data); err != nil {
		return nil, err
	}
	var extra [1]byte
	if n, err := f.Read(extra[:]); n != 0 || (err != nil && !errors.Is(err, io.EOF)) {
		return nil, errors.New("predict: model bundle changed while being read")
	}
	return ParseModelBundle(data)
}
