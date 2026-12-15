package totp

import (
	"crypto/rand"
	"math/big"
	"strings"
)

const (
	// RecoveryCodeCount is the number of recovery codes generated at once
	RecoveryCodeCount = 10
	// recoveryCodeGroup is the length of each half of a code ("xxxxx-xxxxx")
	recoveryCodeGroup = 5
	// recoveryAlphabet excludes ambiguous characters (0/O, 1/I/L): 31 symbols, ~49 bits of entropy per code
	recoveryAlphabet = "23456789abcdefghjkmnpqrstuvwxyz"
)

// GenerateRecoveryCodes returns n single use recovery codes formatted as "xxxxx-xxxxx"
func GenerateRecoveryCodes(n int) ([]string, error) {
	codes := make([]string, 0, n)
	max := big.NewInt(int64(len(recoveryAlphabet)))
	for len(codes) < n {
		var sb strings.Builder
		for i := 0; i < 2*recoveryCodeGroup; i++ {
			if i == recoveryCodeGroup {
				sb.WriteByte('-')
			}
			idx, err := rand.Int(rand.Reader, max)
			if err != nil {
				return nil, err
			}
			sb.WriteByte(recoveryAlphabet[idx.Int64()])
		}
		codes = append(codes, sb.String())
	}
	return codes, nil
}

// NormalizeRecoveryCode lowercases a recovery code and strips separators, so that "ABCDE-FGHJK",
// "abcde fghjk" and "abcdefghjk" are the same code. Hashes are always computed on the normalized form.
func NormalizeRecoveryCode(code string) string {
	return strings.ToLower(strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimSpace(code)))
}

// LooksLikeRecoveryCode distinguishes a recovery code from an authenticator code
func LooksLikeRecoveryCode(code string) bool {
	return len(NormalizeRecoveryCode(code)) == 2*recoveryCodeGroup
}
