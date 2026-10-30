package stay

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

const tentCheckinPrefix = "onetent:checkin:"

func tentSig(secret, tentID string) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte("tent-checkin:" + tentID))
	return hex.EncodeToString(m.Sum(nil))[:32]
}

// TentCheckinContent is what gets printed as the QR at a tent.
func TentCheckinContent(secret, tentID string) string {
	return tentCheckinPrefix + tentID + ":" + tentSig(secret, tentID)
}

// ParseTentCheckin verifies scanned QR content and returns the tent id.
func ParseTentCheckin(secret, content string) (string, bool) {
	content = strings.TrimSpace(content)
	if !strings.HasPrefix(content, tentCheckinPrefix) {
		return "", false
	}
	rest := strings.TrimPrefix(content, tentCheckinPrefix)
	i := strings.LastIndex(rest, ":")
	if i <= 0 {
		return "", false
	}
	tentID, sig := rest[:i], rest[i+1:]
	if !hmac.Equal([]byte(sig), []byte(tentSig(secret, tentID))) {
		return "", false
	}
	return tentID, true
}
