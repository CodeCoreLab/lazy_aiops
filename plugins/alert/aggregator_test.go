package alert

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
)

func TestHashSHA256(t *testing.T) {
	a := &Aggregator{}
	data := "rule|target|metric|critical"
	hash := a.hashSHA256(data)
	if !strings.HasPrefix(hash, "v2:") {
		t.Error("hash should have v2: prefix")
	}
	raw := sha256.Sum256([]byte("v2:" + data))
	expected := hex.EncodeToString(raw[:])
	if hash != expected {
		t.Error("hash mismatch")
	}
}

func TestFingerprintVersionPrefix(t *testing.T) {
	a := &Aggregator{}
	fp := a.generateFingerprint(&Alert{
		RuleID:  "r1",
		Target:  "t1",
		Metric:  "m1",
		Severity: "P1",
	})
	if !strings.HasPrefix(fp, "v2:") {
		t.Error("fingerprint should have v2: prefix")
	}
}
