// Package crypto provides AES-256-GCM encryption/decryption utilities
package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"strings"
)

const (
	// EncryptedPrefix is prepended to encrypted values to identify them.
	EncryptedPrefix = "enc:"
)

var (
	ErrInvalidKey        = errors.New("encryption key must be 32 bytes")
	ErrInvalidCiphertext = errors.New("invalid ciphertext format")
	ErrDecryptionFailed  = errors.New("decryption failed")
)

// Encrypt encrypts plaintext using AES-256-GCM with the provided key.
// Returns base64 encoded ciphertext with "enc:" prefix.
func Encrypt(plaintext, key string) (string, error) {
	if plaintext == "" {
		return "", nil
	}

	if IsEncrypted(plaintext) {
		// Already encrypted, return as-is
		return plaintext, nil
	}

	return seal(plaintext, key)
}

// seal encrypts plaintext and adds the prefix.
func seal(plaintext, key string) (string, error) {
	if len(key) != 32 {
		return "", ErrInvalidKey
	}

	block, err := aes.NewCipher([]byte(key))
	if err != nil {
		return "", err
	}

	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}

	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}

	ciphertext := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	encoded := base64.StdEncoding.EncodeToString(ciphertext)

	return EncryptedPrefix + encoded, nil
}

// Decrypt decrypts ciphertext using AES-256-GCM with the provided key.
// Expects base64 encoded ciphertext with "enc:" prefix.
func Decrypt(ciphertext, key string) (string, error) {
	if ciphertext == "" {
		return "", nil
	}

	if !IsEncrypted(ciphertext) {
		// Not encrypted, return as-is
		return ciphertext, nil
	}

	if len(key) != 32 {
		return "", ErrInvalidKey
	}

	// Remove prefix
	ciphertext = strings.TrimPrefix(ciphertext, EncryptedPrefix)

	data, err := base64.StdEncoding.DecodeString(ciphertext)
	if err != nil {
		return "", ErrInvalidCiphertext
	}

	block, err := aes.NewCipher([]byte(key))
	if err != nil {
		return "", err
	}

	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}

	nonceSize := gcm.NonceSize()
	if len(data) < nonceSize {
		return "", ErrInvalidCiphertext
	}

	nonce, ciphertextBytes := data[:nonceSize], data[nonceSize:]
	plaintext, err := gcm.Open(nil, nonce, ciphertextBytes, nil)
	if err != nil {
		return "", ErrDecryptionFailed
	}

	return string(plaintext), nil
}

// IsEncrypted checks if a value is encrypted by looking for the prefix.
func IsEncrypted(value string) bool {
	return strings.HasPrefix(value, EncryptedPrefix)
}

// ErrNotOldKey is returned by Reencrypt for a value that decrypts with neither key.
var ErrNotOldKey = errors.New("value is not encrypted with the old or the new key")

// Reencrypt decrypts value with oldKey and encrypts it again with newKey. Values that are not
// encrypted are returned unchanged, and so are values already encrypted with newKey, so a
// rotation that stopped half way can be run again. changed reports whether value was rewritten.
func Reencrypt(value, oldKey, newKey string) (out string, changed bool, err error) {
	if !IsEncrypted(value) {
		return value, false, nil
	}
	plain, err := Decrypt(value, oldKey)
	if err != nil {
		if _, nerr := Decrypt(value, newKey); nerr == nil {
			return value, false, nil
		}
		return value, false, ErrNotOldKey
	}
	out, err = seal(plain, newKey)
	if err != nil {
		return value, false, err
	}
	return out, true, nil
}
