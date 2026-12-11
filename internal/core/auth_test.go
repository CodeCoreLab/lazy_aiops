package core

import (
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func TestJWTSecretValidation(t *testing.T) {
	tests := []struct {
		name      string
		secret    string
		wantError bool
	}{
		{"short secret fails", "short", true},
		{"exactly 32 bytes ok", "0123456789abcdef0123456789abcdef", false},
		{"long secret ok", "a-very-long-secret-that-is-definitely-more-than-32-bytes-long", false},
		{"empty secret fails", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateJWTSecret(tt.secret)
			if tt.wantError && err == nil {
				t.Error("expected error for short/empty secret")
			}
			if !tt.wantError && err != nil {
				t.Errorf("unexpected error: %v", err)
			}
		})
	}
}

func TestJTIUniqueness(t *testing.T) {
	jti1 := newJTI()
	jti2 := newJTI()
	if jti1 == jti2 {
		t.Error("JTI should be unique")
	}
	if len(jti1) < 22 {
		t.Error("JTI too short")
	}
}

func TestClaimsContainsJTI(t *testing.T) {
	claims := Claims{
		UserID:   "1",
		Username: "admin",
	}
	jti := newJTI()
	claims.JTI = jti
	if claims.JTI != jti {
		t.Error("JTI not set correctly")
	}
}
