package util

import (
	"net/http"
	"net/netip"
	"testing"
	"time"
)

func TestIsAllowedEndpointIP(t *testing.T) {
	cases := []struct {
		ip           string
		allowPrivate bool
		wantErr      bool
	}{
		{"8.8.8.8", false, false},
		{"127.0.0.1", false, true},
		{"127.0.0.1", true, false},
		{"10.0.0.5", false, true},
		{"10.0.0.5", true, false},
		{"192.168.1.10", false, true},
		{"192.168.1.10", true, false},
		{"169.254.169.254", false, true},
		{"169.254.169.254", true, true}, // 元数据地址即使允许私网也必须拒绝
		{"100.64.0.1", false, true},
		{"100.64.0.1", true, true},
		{"0.0.0.0", false, true},
		{"0.0.0.0", true, true},
		{"224.0.0.1", false, true},
		{"::1", false, true},
		{"::1", true, false},
		{"::ffff:127.0.0.1", false, true},
		{"fe80::1", true, true},
	}
	for _, tc := range cases {
		addr := netip.MustParseAddr(tc.ip)
		err := IsAllowedEndpointIP(addr, tc.allowPrivate)
		if (err != nil) != tc.wantErr {
			t.Errorf("IsAllowedEndpointIP(%s, allowPrivate=%v) err=%v, wantErr=%v", tc.ip, tc.allowPrivate, err, tc.wantErr)
		}
	}
}

func TestValidateEndpointURL(t *testing.T) {
	okCases := []struct {
		raw          string
		allowPrivate bool
	}{
		{"http://8.8.8.8:8000/v1", false},
		{"https://1.1.1.1/health", false},
		{"http://127.0.0.1:8000", true},
		{"http://10.0.0.8:8000/prefix", true},
	}
	for _, tc := range okCases {
		if err := ValidateEndpointURL(tc.raw, tc.allowPrivate); err != nil {
			t.Errorf("ValidateEndpointURL(%q, %v) unexpected error: %v", tc.raw, tc.allowPrivate, err)
		}
	}
	badCases := []struct {
		raw          string
		allowPrivate bool
	}{
		{"", false},
		{"file:///etc/passwd", true},
		{"gopher://8.8.8.8:70/", true},
		{"http://user:pass@8.8.8.8:8000", false},
		{"http://127.0.0.1:8000", false},
		{"http://10.0.0.8:8000", false},
		{"http://169.254.169.254/latest/meta-data", true},
		{"http://8.8.8.8:8000?x=1", false},
		{"http://8.8.8.8:8000/#frag", false},
		{"http://8.8.8.8:notaport", false},
	}
	for _, tc := range badCases {
		if err := ValidateEndpointURL(tc.raw, tc.allowPrivate); err == nil {
			t.Errorf("ValidateEndpointURL(%q, %v) expected error", tc.raw, tc.allowPrivate)
		}
	}
}

func TestSafeHTTPClientRejectsLinkLocalRedirectAndPrivateByPolicy(t *testing.T) {
	client := NewSafeHTTPClient(2*time.Second, false)
	if client.Timeout != 2*time.Second {
		t.Fatalf("timeout=%v", client.Timeout)
	}
	if client.CheckRedirect == nil {
		t.Fatal("redirect policy must be configured")
	}
	req, _ := http.NewRequest(http.MethodGet, "http://8.8.8.8/redirect", nil)
	if err := client.CheckRedirect(req, nil); err == nil {
		t.Fatal("redirects must be rejected")
	}
	if client.Transport == nil {
		t.Fatal("transport must be configured")
	}
}
