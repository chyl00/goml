package validation

import (
	"strings"
	"testing"

	"base/internal/types"
)

func TestValidateUsernameRules(t *testing.T) {
	valid := []string{"alice", "user_1", "A1_b2", "abcd"}
	for _, name := range valid {
		if got, err := ValidateUsername("  " + name + "  "); err != nil || got != name {
			t.Errorf("ValidateUsername(%q) = %q, %v; want %q, nil", name, got, err, name)
		}
	}
	invalid := map[string]string{
		"":                      "请输入用户名",
		"abc":                   "用户名长度需为 4-20 位",
		"21345":                 "用户名不能为纯数字",
		"123456":                "用户名不能为纯数字",
		"12345_":                "", // 合法（包含下划线，非纯数字）
		"a123":                  "", // 合法（包含字母，非纯数字）
		"bad-name":              "用户名仅支持字母、数字、下划线",
		"中文abc":                 "用户名仅支持字母、数字、下划线",
		strings.Repeat("a", 21): "用户名长度需为 4-20 位",
	}
	for input, wantMsg := range invalid {
		_, err := ValidateUsername(input)
		if wantMsg == "" {
			if err != nil {
				t.Errorf("ValidateUsername(%q) unexpected error: %v", input, err)
			}
			continue
		}
		if err == nil || err.Error() != wantMsg {
			t.Errorf("ValidateUsername(%q) err = %v, want %q", input, err, wantMsg)
		}
	}
}

func TestValidatePasswordRulesAndNoSecretLeak(t *testing.T) {
	for _, pwd := range []string{"123456", strings.Repeat("a", 30)} {
		if err := ValidatePassword(pwd); err != nil {
			t.Errorf("ValidatePassword len=%d unexpected error: %v", len(pwd), err)
		}
	}
	secret := "p@ssw0rd-very-long-secret-0123456789"
	for _, pwd := range []string{"", "12345", strings.Repeat("x", 31), secret} {
		err := ValidatePassword(pwd)
		if err == nil {
			t.Errorf("ValidatePassword(%q...) expected error", pwd[:min(4, len(pwd))])
			continue
		}
		if pwd != "" && (strings.Contains(err.Error(), pwd) || strings.Contains(err.Error(), secret)) {
			t.Errorf("password leaked in validation error: %v", err)
		}
		if pwd == "" || pwd == "12345" || len(pwd) == 31 {
			if err.Error() != "密码长度需为 6-30 位" && err.Error() != "请输入密码" {
				t.Errorf("unexpected message: %q", err.Error())
			}
		}
	}
}

func TestValidateOptionalPhoneEmailAge(t *testing.T) {
	if phone, err := ValidateOptionalPhone(" 13800138000 "); err != nil || phone != "13800138000" {
		t.Errorf("valid phone = %q, %v", phone, err)
	}
	for _, bad := range []string{"1380013800", "12800138000", "1380013800a", "23800138000"} {
		if _, err := ValidateOptionalPhone(bad); err == nil {
			t.Errorf("phone %q should be invalid", bad)
		}
	}
	if _, err := ValidateOptionalPhone(""); err != nil {
		t.Errorf("empty optional phone should pass: %v", err)
	}

	if email, err := ValidateOptionalEmail("  Alice.Test+1@Example.COM "); err != nil || email != "alice.test+1@example.com" {
		t.Errorf("valid email = %q, %v", email, err)
	}
	for _, bad := range []string{"alice", "alice@", "@example.com", "a b@example.com", "alice@example"} {
		if _, err := ValidateOptionalEmail(bad); err == nil {
			t.Errorf("email %q should be invalid", bad)
		}
	}
	if _, err := ValidateOptionalEmail(""); err != nil {
		t.Errorf("empty optional email should pass: %v", err)
	}

	for _, age := range []int{0, 1, 150} {
		v := age
		if err := ValidateAge(&v); err != nil {
			t.Errorf("age %d should pass: %v", age, err)
		}
	}
	for _, age := range []int{-1, 151} {
		v := age
		if err := ValidateAge(&v); err == nil {
			t.Errorf("age %d should fail", age)
		}
	}
	if err := ValidateAge(nil); err != nil {
		t.Errorf("nil age should pass: %v", err)
	}
}

func TestValidateRequestUserContracts(t *testing.T) {
	age := 18
	valid := &types.RegisterReq{
		Username: "alice_1", Password: "secret1", Email: "A@B.COM", Phone: "13800138000", Age: &age,
	}
	if err := ValidateRequest(valid); err != nil {
		t.Fatalf("valid register: %v", err)
	}
	if valid.Username != "alice_1" || valid.Email != "a@b.com" || valid.Gender != GenderUnknown || valid.Status != StatusActive {
		t.Fatalf("register normalization mismatch: %+v", valid)
	}

	bad := &types.UpdateUserReq{ID: "1"}
	if err := ValidateRequest(bad); err != nil {
		t.Fatalf("empty partial update should pass: %v", err)
	}
	status := "locked"
	badStatus := &types.UpdateUserReq{ID: "1", Status: &status}
	if err := ValidateRequest(badStatus); err == nil || !strings.Contains(err.Error(), "用户状态不合法") {
		t.Fatalf("bad status err = %v", err)
	}
	badList := &types.UserListReq{Limit: 201}
	if err := ValidateRequest(badList); err == nil {
		t.Fatal("limit 201 should fail")
	}
	badOffset := &types.UserListReq{Offset: -1}
	if err := ValidateRequest(badOffset); err == nil {
		t.Fatal("negative offset should fail")
	}
	if err := ValidateRequest(&types.ResetReq{Token: "tok", Password: "123"}); err == nil {
		t.Fatal("short reset password should fail")
	}
	if err := ValidateRequest(&types.LoginReq{Username: "1234", Password: "123456"}); err == nil {
		t.Fatal("all-digit username should fail")
	}
	// 登录/找回密码兼容历史存量短用户名（生产库存在 3 位管理员账号 bob），新建账号仍严格要求 4-20 位。
	if err := ValidateRequest(&types.LoginReq{Username: "bob", Password: "bob-pass"}); err != nil {
		t.Fatalf("legacy 3-char username login should pass: %v", err)
	}
	if err := ValidateRequest(&types.ForgotReq{Username: "bob"}); err != nil {
		t.Fatalf("legacy 3-char username forgot should pass: %v", err)
	}
	if _, err := ValidateExistingUsername("bad-name"); err == nil {
		t.Fatal("legacy username must still only allow letters/digits/underscore")
	}
	if _, err := ValidateExistingUsername(strings.Repeat("a", 21)); err == nil {
		t.Fatal("legacy username longer than 20 should fail")
	}
}
