package bootstrap

import (
	"strings"
	"testing"
)

func TestBootstrapAdminInputValidation(t *testing.T) {
	if _, _, err := BootstrapAdminUser(nil, "bad name!", "long-enough-password"); err == nil {
		t.Errorf("invalid username should be rejected")
	}
	if _, _, err := BootstrapAdminUser(nil, "admin", "short"); err == nil || !strings.Contains(err.Error(), "at least 12") {
		t.Errorf("short password should be rejected, got %v", err)
	}
}
