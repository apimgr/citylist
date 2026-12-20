package config

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
)

const encryptedSecretPrefix = "enc:v1:"

func encryptAtRest(value, encodedKey string) (string, error) {
	key, err := base64.StdEncoding.DecodeString(encodedKey)
	if err != nil || len(key) != 32 {
		return "", errors.New("at-rest encryption key must be a base64-encoded 32-byte AES-256 key")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", fmt.Errorf("create at-rest encryption cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("create at-rest encryption mode: %w", err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("generate at-rest encryption nonce: %w", err)
	}
	sealed := gcm.Seal(nonce, nonce, []byte(value), nil)
	return encryptedSecretPrefix + base64.StdEncoding.EncodeToString(sealed), nil
}

func decryptAtRest(value, encodedKey string) (string, error) {
	if len(value) < len(encryptedSecretPrefix) || value[:len(encryptedSecretPrefix)] != encryptedSecretPrefix {
		return "", errors.New("at-rest encrypted value has an unsupported format")
	}
	key, err := base64.StdEncoding.DecodeString(encodedKey)
	if err != nil || len(key) != 32 {
		return "", errors.New("at-rest encryption key must be a base64-encoded 32-byte AES-256 key")
	}
	sealed, err := base64.StdEncoding.DecodeString(value[len(encryptedSecretPrefix):])
	if err != nil {
		return "", errors.New("at-rest encrypted value is invalid base64")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", fmt.Errorf("create at-rest decryption cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("create at-rest decryption mode: %w", err)
	}
	if len(sealed) < gcm.NonceSize()+gcm.Overhead() {
		return "", errors.New("at-rest encrypted value is truncated")
	}
	nonce, ciphertext := sealed[:gcm.NonceSize()], sealed[gcm.NonceSize():]
	plaintext, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", errors.New("at-rest encrypted value cannot be decrypted")
	}
	return string(plaintext), nil
}
