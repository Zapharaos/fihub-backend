package bitcoin

import (
	"crypto/sha256"
	"math/big"
	"strings"
)

const base58Alphabet = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"

// decodeBase58 decodes a base58 string (nil when invalid)
func decodeBase58(s string) []byte {
	n := new(big.Int)
	radix := big.NewInt(58)
	for _, r := range s {
		i := strings.IndexRune(base58Alphabet, r)
		if i < 0 {
			return nil
		}
		n.Mul(n, radix)
		n.Add(n, big.NewInt(int64(i)))
	}
	decoded := n.Bytes()
	zeros := 0
	for zeros < len(s) && s[zeros] == '1' {
		zeros++
	}
	return append(make([]byte, zeros), decoded...)
}

// validBase58Check checks a legacy mainnet address: P2PKH (version 0x00, "1...") or P2SH (0x05, "3...")
func validBase58Check(addr string) bool {
	b := decodeBase58(addr)
	if len(b) != 25 {
		return false
	}
	first := sha256.Sum256(b[:21])
	second := sha256.Sum256(first[:])
	for i := 0; i < 4; i++ {
		if b[21+i] != second[i] {
			return false
		}
	}
	return b[0] == 0x00 || b[0] == 0x05
}

const bech32Charset = "qpzry9x8gf2tvdw0s3jn54khce6mua7l"

const (
	bech32Const  = 1
	bech32mConst = 0x2bc830a3
)

func bech32Polymod(values []byte) uint32 {
	gen := [5]uint32{0x3b6a57b2, 0x26508e6d, 0x1ea119fa, 0x3d4233dd, 0x2a1462b3}
	chk := uint32(1)
	for _, v := range values {
		top := chk >> 25
		chk = (chk&0x1ffffff)<<5 ^ uint32(v)
		for i := 0; i < 5; i++ {
			if (top>>uint(i))&1 == 1 {
				chk ^= gen[i]
			}
		}
	}
	return chk
}

func bech32HRPExpand(hrp string) []byte {
	result := make([]byte, 0, len(hrp)*2+1)
	for i := 0; i < len(hrp); i++ {
		result = append(result, hrp[i]>>5)
	}
	result = append(result, 0)
	for i := 0; i < len(hrp); i++ {
		result = append(result, hrp[i]&31)
	}
	return result
}

// convertBits regroups 5 bits groups to 8 bits bytes (no padding allowed beyond 4 zero bits)
func convertBits(data []byte) ([]byte, bool) {
	acc, bits := uint32(0), uint(0)
	var result []byte
	for _, v := range data {
		acc = acc<<5 | uint32(v)
		bits += 5
		for bits >= 8 {
			bits -= 8
			result = append(result, byte(acc>>bits))
		}
	}
	if bits >= 5 || (acc<<(8-bits))&0xff != 0 {
		return nil, false
	}
	return result, true
}

// validSegwit checks a mainnet segwit address (BIP-173 bech32 for v0, BIP-350 bech32m for v1+)
func validSegwit(addr string) bool {
	if len(addr) < 14 || len(addr) > 90 {
		return false
	}
	lower := strings.ToLower(addr)
	if lower != addr && strings.ToUpper(addr) != addr {
		return false // mixed case
	}
	pos := strings.LastIndexByte(lower, '1')
	if pos < 1 || lower[:pos] != "bc" || pos+7 > len(lower) {
		return false
	}
	data := make([]byte, 0, len(lower)-pos-1)
	for _, r := range lower[pos+1:] {
		i := strings.IndexRune(bech32Charset, r)
		if i < 0 {
			return false
		}
		data = append(data, byte(i))
	}
	checksum := bech32Polymod(append(bech32HRPExpand("bc"), data...))
	payload := data[:len(data)-6]
	if len(payload) < 1 {
		return false
	}
	version := payload[0]
	if version > 16 {
		return false
	}
	if (version == 0 && checksum != bech32Const) || (version != 0 && checksum != bech32mConst) {
		return false
	}
	program, ok := convertBits(payload[1:])
	if !ok || len(program) < 2 || len(program) > 40 {
		return false
	}
	if version == 0 && len(program) != 20 && len(program) != 32 {
		return false
	}
	return true
}

// IsExtendedKey reports whether s looks like an extended public key (xpub, ypub, zpub...)
func IsExtendedKey(s string) bool {
	for _, prefix := range []string{"xpub", "ypub", "zpub", "tpub", "upub", "vpub", "Ypub", "Zpub"} {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	return false
}

// ValidAddress checks a bitcoin mainnet address (legacy, P2SH, segwit v0 and taproot).
// Extended public keys are refused: deriving their addresses is not supported.
func ValidAddress(addr string) bool {
	switch {
	case IsExtendedKey(addr):
		return false
	case strings.HasPrefix(strings.ToLower(addr), "bc1"):
		return validSegwit(addr)
	case strings.HasPrefix(addr, "1") || strings.HasPrefix(addr, "3"):
		return validBase58Check(addr)
	}
	return false
}

// NormalizeAddress returns the canonical form of a valid address (segwit addresses are lower-cased)
func NormalizeAddress(addr string) string {
	addr = strings.TrimSpace(addr)
	if strings.HasPrefix(strings.ToLower(addr), "bc1") {
		return strings.ToLower(addr)
	}
	return addr
}
