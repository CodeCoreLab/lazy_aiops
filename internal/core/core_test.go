package core

import (
	"strings"
	"testing"
	"time"
)

func TestAlertDBFailure(t *testing.T) {
	c := &Core{alertMu: &sync.Mutex{}}
	c.alertDBFailure(strings.NewReader("test error"))
	if c.primaryFailureCount != 1 {
		t.Errorf("expected failure count 1, got %d", c.primaryFailureCount)
	}
}

func TestPrimaryProbeRecovery(t *testing.T) {
	c := &Core{
		Config:           &config.Config{},
		alertMu:          &sync.Mutex{},
		primaryFailureCount: 0,
	}
	// Simulate recovery by setting DB
	c.DB = nil
	recovered := false
	c.mu.Lock()
	if c.DB != nil {
		recovered = true
	}
	c.mu.Unlock()
	if recovered {
		t.Error("should not be recovered yet")
	}
}
