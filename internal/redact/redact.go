package redact

import (
	"crypto/sha256"
	"encoding/hex"
)

const fingerprintLength = 12

func Fingerprint(secret string) string {
	digest := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(digest[:])[:fingerprintLength]
}

func Mask(secret string) string {
	chars := []rune(secret)
	if len(chars) <= 8 {
		return "[redacted]"
	}
	return string(chars[:4]) + "..." + string(chars[len(chars)-4:])
}
