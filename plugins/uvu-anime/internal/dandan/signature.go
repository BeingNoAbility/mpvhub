package dandan

import (
	"crypto/md5" //nolint:gosec // G501: Dandanplay API protocol requires MD5 helper
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
)

func Signature(appID string, timestamp int64, path string, appSecret string) string {
	raw := fmt.Sprintf("%s%d%s%s", appID, timestamp, path, appSecret)
	sum := sha256.Sum256([]byte(raw))
	return base64.StdEncoding.EncodeToString(sum[:])
}

func MD5Hex(data []byte) string {
	sum := md5.Sum(data) //nolint:gosec // G401: Dandanplay API protocol requires MD5
	return hex.EncodeToString(sum[:])
}

func SHA256Hex(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}
