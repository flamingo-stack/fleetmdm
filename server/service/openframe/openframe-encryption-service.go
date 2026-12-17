package openframe

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"errors"
	"fmt"

	"github.com/rs/zerolog/log"
)

// legacyTokenKey is a published constant, not a secret: the key old agents pass as --openframe-secret for the encrypted token file.
const legacyTokenKey = "12345678901234567890123456789012"

type OpenframeEncryptionService struct {
	encryptionKey   string
	decryptErrCount int
}

func NewOpenframeEncryptionService(encryptionKey string) *OpenframeEncryptionService {
	if encryptionKey == "" {
		encryptionKey = legacyTokenKey
	}
	return &OpenframeEncryptionService{
		encryptionKey: encryptionKey,
	}
}

func (es *OpenframeEncryptionService) Decrypt(data string) ([]byte, error) {
	encryptedData, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		es.decryptErrCount++
		if es.decryptErrCount % openframeTokenRefreshErrorLogInterval == 1 {
			log.Error().Err(err).Msg("Error decoding base64 data")
		}
		return nil, err
	}

	// aes.NewCipher also takes 16- and 24-byte keys; meshagent and osquery accept only AES-256.
	if len(es.encryptionKey) != 32 {
		return nil, errors.New("openframe secret must be 32 bytes")
	}

	block, err := aes.NewCipher([]byte(es.encryptionKey))
	if err != nil {
		es.decryptErrCount++
		if es.decryptErrCount % openframeTokenRefreshErrorLogInterval == 1 {
			log.Error().Err(err).Msg("Error creating cipher")
		}
		return nil, err
	}

	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}

	if len(encryptedData) < gcm.NonceSize() {
		return nil, fmt.Errorf("ciphertext too short")
	}

	nonce := encryptedData[:gcm.NonceSize()]
	ciphertext := encryptedData[gcm.NonceSize():]

	plaintext, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		es.decryptErrCount++
		if es.decryptErrCount % openframeTokenRefreshErrorLogInterval == 1 {
			log.Error().Err(err).Msg("Error decrypting data")
		}
		return nil, err
	}
	es.decryptErrCount = 0

	return plaintext, nil
}
