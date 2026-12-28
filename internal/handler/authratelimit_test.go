package handler

import (
	"testing"
	"time"
)

func TestAuthRateLimiterWindowAndReset(t *testing.T) {
	l := newAuthRateLimiter()
	key := "login-account|1.2.3.4|alice"
	for i := 0; i < 3; i++ {
		if ok, _ := l.allow(key, 3, time.Minute); !ok {
			t.Fatalf("attempt %d should be allowed", i+1)
		}
	}
	if ok, retry := l.allow(key, 3, time.Minute); ok || retry < 1 {
		t.Fatalf("4th attempt should be limited with retry>=1, got ok=%v retry=%d", ok, retry)
	}
	l.reset(key)
	if ok, _ := l.allow(key, 3, time.Minute); !ok {
		t.Fatal("attempt after reset should be allowed")
	}
}
