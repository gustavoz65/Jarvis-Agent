package security

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
)

// Box encrypts credentials that have to be stored. The database never holds the key, so a copy of it
// gives nothing away.
type Box struct{ aead cipher.AEAD }

// NewKey returns a random key for NewBox.
func NewKey() string {
	key := make([]byte, 32)
	_, _ = rand.Read(key) // never fails
	return base64.StdEncoding.EncodeToString(key)
}

// NewBox uses a key of 32 bytes in base64.
func NewBox(key string) (*Box, error) {
	raw, err := base64.StdEncoding.DecodeString(key)
	if err != nil || len(raw) != 32 {
		return nil, errors.New("must be 32 random bytes in base64, such as the output of `openssl rand -base64 32`")
	}
	block, err := aes.NewCipher(raw)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	return &Box{aead}, err
}

// Seal encrypts. The text can only be opened with the same place, so moving it to another row or user
// of the database does not work.
func (b *Box) Seal(plain []byte, place string) []byte {
	return b.aead.Seal(nil, nil, plain, []byte(place)) //nolint:gosec // this mode makes a random nonce of its own
}

// Open decrypts what Seal returned.
func (b *Box) Open(sealed []byte, place string) ([]byte, error) {
	plain, err := b.aead.Open(nil, nil, sealed, []byte(place))
	if err != nil {
		return nil, errors.New("the stored credential does not open with this JARVIS_VAULT_KEY")
	}
	return plain, nil
}
