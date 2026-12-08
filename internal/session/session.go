// Package session formats OpenCode session identifiers.
//
// It is pure: it hashes bytes and renders a fixed-width identifier. It does
// not validate client-supplied identifiers; OpenCode accepts any non-empty
// value, so shape is the client's business.
package session

import (
	"crypto/sha256"
	"encoding/hex"
	"math/big"
	"strings"
)

// ID is an OpenCode session identifier.
type ID string

// FallbackID is used when no client session was sent and the body is not a
// stateless conversation this proxy understands. A fixed value keeps gateway
// routing and prompt-cache affinity stable across requests; a random value
// would defeat both.
const FallbackID ID = "ses_00000000000000000000000000"

const (
	idPrefix    = "ses_"
	base62      = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	hexBytes    = 6  // 12 lowercase hex characters.
	base62Bytes = 10 // Fits 14 base62 digits without overflow.
	base62Width = 14
)

// Derive returns a stable OpenCode-shaped ID for a canonical conversation
// prefix: ses_<12 lowercase hex><14 base62>.
func Derive(canonicalPrefix []byte) ID {
	sum := sha256.Sum256(canonicalPrefix)
	return format(sum[:])
}

func format(data []byte) ID {
	var b strings.Builder
	b.Grow(len(idPrefix) + hexBytes*2 + base62Width)
	b.WriteString(idPrefix)
	b.WriteString(hex.EncodeToString(data[:hexBytes]))
	b.WriteString(base62Fixed(data[hexBytes:hexBytes+base62Bytes], base62Width))
	return ID(b.String())
}

// base62Fixed encodes data as exactly width base62 digits, left-padded with
// '0'. Encoding the whole integer once avoids the modulo bias of byte%62.
func base62Fixed(data []byte, width int) string {
	n := new(big.Int).SetBytes(data)
	base := big.NewInt(int64(len(base62)))
	mod := new(big.Int)
	out := make([]byte, width)
	for i := width - 1; i >= 0; i-- {
		n.DivMod(n, base, mod)
		out[i] = base62[mod.Int64()]
	}
	return string(out)
}
