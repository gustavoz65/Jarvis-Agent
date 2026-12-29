package vault

import (
	"crypto/hmac"
	"crypto/sha1" //nolint:gosec // what RFC 6238 and the sites that use it ask for
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"hash"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gustavoz65/jarvis-agent/internal/apperr"
)

var errCodeKey = apperr.Invalidf("this is not the key of an authenticator; it is a code in base32 or an otpauth:// address")

// Code returns the code that an authenticator app would show (RFC 6238). The key is the text in base32
// that sites show below the QR code, or the otpauth:// address inside the QR code.
func Code(key string, at time.Time) (string, error) {
	digits, period, algorithm := 6, 30, "SHA1"
	if strings.HasPrefix(key, "otpauth://") {
		u, err := url.Parse(key)
		if err != nil || u.Host != "totp" {
			return "", errCodeKey
		}
		q := u.Query()
		key = q.Get("secret")
		if v := q.Get("digits"); v != "" {
			digits, _ = strconv.Atoi(v)
		}
		if v := q.Get("period"); v != "" {
			period, _ = strconv.Atoi(v)
		}
		if v := q.Get("algorithm"); v != "" {
			algorithm = strings.ToUpper(v)
		}
	}
	hashes := map[string]func() hash.Hash{"SHA1": sha1.New, "SHA256": sha256.New, "SHA512": sha512.New}
	key = strings.ToUpper(strings.TrimRight(strings.NewReplacer(" ", "", "-", "").Replace(key), "="))
	raw, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(key)
	if err != nil || len(raw) < 10 || digits < 6 || digits > 8 || period < 1 || hashes[algorithm] == nil {
		return "", errCodeKey
	}
	mac := hmac.New(hashes[algorithm], raw)
	_ = binary.Write(mac, binary.BigEndian, at.Unix()/int64(period)) // a hash never fails
	sum := mac.Sum(nil)
	n := uint64(binary.BigEndian.Uint32(sum[sum[len(sum)-1]&15:]) & 0x7fffffff)
	mod := uint64(1)
	for range digits {
		mod *= 10
	}
	return fmt.Sprintf("%0*d", digits, n%mod), nil
}
