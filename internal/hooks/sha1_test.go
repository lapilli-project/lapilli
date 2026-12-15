package hooks

import (
	"crypto/hmac"
	"crypto/sha1"
)

func sha1MAC(key, msg []byte) []byte {
	h := hmac.New(sha1.New, key)
	h.Write(msg)
	return h.Sum(nil)
}
