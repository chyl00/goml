package webhook

import "testing"

func TestValidateURLRejectsSSRFTargets(t *testing.T) {
	for _, raw := range []string{
		"",
		"file:///etc/passwd",
		"http://user:pass@8.8.8.8/hook",
		"http://127.0.0.1:8080/hook",
		"http://10.0.0.1/hook",
		"http://169.254.169.254/latest/meta-data",
		"http://100.64.0.1/hook", // CGNAT shared address space
		"http://[::1]/hook",
		"http://224.0.0.1/hook",
	} {
		if err := ValidateURL(raw); err == nil {
			t.Errorf("ValidateURL(%q) = nil, want rejection", raw)
		}
	}
	for _, raw := range []string{
		"http://8.8.8.8/hook",
		"https://1.1.1.1/callback?token=abc",
	} {
		if err := ValidateURL(raw); err != nil {
			t.Errorf("ValidateURL(%q) unexpected error: %v", raw, err)
		}
	}
}
