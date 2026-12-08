package ethereum

import (
	"encoding/hex"
	"regexp"
	"strings"

	"golang.org/x/crypto/sha3"
)

var addressRegex = regexp.MustCompile(`^0x[0-9a-fA-F]{40}$`)

// ValidAddress checks an EVM address; a mixed case address must match its EIP-55 checksum
func ValidAddress(addr string) bool {
	if !addressRegex.MatchString(addr) {
		return false
	}
	body := addr[2:]
	if body == strings.ToLower(body) || body == strings.ToUpper(body) {
		return true
	}
	return checksumAddress(addr) == addr
}

// checksumAddress returns the EIP-55 form of an address
func checksumAddress(addr string) string {
	lower := strings.ToLower(addr[2:])
	h := sha3.NewLegacyKeccak256()
	h.Write([]byte(lower))
	hash := hex.EncodeToString(h.Sum(nil))
	out := []byte(lower)
	for i, c := range out {
		if c >= 'a' && c <= 'f' && hash[i] >= '8' {
			out[i] = c - 32
		}
	}
	return "0x" + string(out)
}
