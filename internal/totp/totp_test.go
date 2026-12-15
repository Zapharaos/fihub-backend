package totp

import (
	"encoding/base32"
	"strings"
	"testing"
	"time"
)

// RFC 6238 appendix B test vectors (SHA1 seed "12345678901234567890"), truncated to 6 digits
func TestCodeAt_RFC6238Vectors(t *testing.T) {
	secret := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString([]byte("12345678901234567890"))
	vectors := map[int64]string{
		59:          "287082",
		1111111109:  "081804",
		1111111111:  "050471",
		1234567890:  "005924",
		2000000000:  "279037",
		20000000000: "353130",
	}
	for unix, want := range vectors {
		got, err := CodeAt(secret, time.Unix(unix, 0))
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("CodeAt(%d) = %s, want %s", unix, got, want)
		}
	}
}

func TestValidate(t *testing.T) {
	secret, err := GenerateSecret()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_700_000_000, 0)
	code, _ := CodeAt(secret, now)

	step, ok := Validate(secret, code, now, 0)
	if !ok || step != Step(now) {
		t.Fatalf("current code rejected")
	}
	// Separators are accepted
	if _, ok = Validate(secret, code[:3]+" "+code[3:], now, 0); !ok {
		t.Error("code with a space rejected")
	}
	// Clock drift of one period is tolerated, two are not
	prev, _ := CodeAt(secret, now.Add(-Period))
	if _, ok = Validate(secret, prev, now, 0); !ok {
		t.Error("previous period rejected")
	}
	old, _ := CodeAt(secret, now.Add(-2*Period))
	if _, ok = Validate(secret, old, now, 0); ok {
		t.Error("code two periods old accepted")
	}
	// Replay: a step already used is rejected
	if _, ok = Validate(secret, code, now, step); ok {
		t.Error("replayed code accepted")
	}
	// Garbage
	for _, bad := range []string{"", "12345", "abcdef", "1234567"} {
		if _, ok = Validate(secret, bad, now, 0); ok {
			t.Errorf("%q accepted", bad)
		}
	}
	if _, ok = Validate("not base32!", code, now, 0); ok {
		t.Error("invalid secret accepted")
	}
}

func TestGenerateSecret(t *testing.T) {
	a, _ := GenerateSecret()
	b, _ := GenerateSecret()
	if a == b || len(a) != 32 {
		t.Fatalf("unexpected secrets %q %q", a, b)
	}
}

func TestURIAndQRCode(t *testing.T) {
	uri := URI("Fihub", "jane@example.com", "JBSWY3DPEHPK3PXP")
	for _, part := range []string{"otpauth://totp/Fihub:jane@example.com?", "secret=JBSWY3DPEHPK3PXP", "issuer=Fihub", "digits=6", "period=30"} {
		if !strings.Contains(uri, part) {
			t.Errorf("uri %q misses %q", uri, part)
		}
	}
	img, err := QRCodeDataURI(uri)
	if err != nil || !strings.HasPrefix(img, "data:image/png;base64,") {
		t.Fatalf("unexpected qr code: %v", err)
	}
}

func TestRecoveryCodes(t *testing.T) {
	codes, err := GenerateRecoveryCodes(RecoveryCodeCount)
	if err != nil || len(codes) != RecoveryCodeCount {
		t.Fatalf("got %d codes, err %v", len(codes), err)
	}
	seen := map[string]bool{}
	for _, c := range codes {
		if len(c) != 11 || c[5] != '-' || seen[c] {
			t.Errorf("bad code %q", c)
		}
		seen[c] = true
		if !LooksLikeRecoveryCode(strings.ToUpper(c)) {
			t.Errorf("%q not recognized", c)
		}
	}
	if NormalizeRecoveryCode(" ABCDE-FGHJK ") != "abcdefghjk" {
		t.Error("normalization failed")
	}
	if LooksLikeRecoveryCode("123456") {
		t.Error("totp code mistaken for a recovery code")
	}
}
