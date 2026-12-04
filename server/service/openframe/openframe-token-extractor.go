package openframe

import (
	"os"
	"regexp"

	"github.com/rs/zerolog/log"
)

var plainJWT = regexp.MustCompile(`^[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+$`)

type OpenframeTokenExtractor struct {
	encryptionService *OpenframeEncryptionService
	tokenFilePath     string
	readErrCount      int
}

func NewOpenframeTokenExtractor(encryptionService *OpenframeEncryptionService, tokenFilePath string) *OpenframeTokenExtractor {
	log.Info().Msgf("Token file path: %s", tokenFilePath)
	return &OpenframeTokenExtractor{
		encryptionService: encryptionService,
		tokenFilePath:     tokenFilePath,
	}
}

func (te *OpenframeTokenExtractor) ExtractToken() (string, error) {
	encryptedData, err := os.ReadFile(te.tokenFilePath)
	if err != nil {
		te.readErrCount++
		if te.readErrCount%openframeTokenRefreshErrorLogInterval == 1 {
			log.Error().Err(err).Msg("Error reading token file")
		}
		return "", err
	}
	te.readErrCount = 0

	// A plain token file holds the JWT itself; anything else is the old encrypted format.
	if plainJWT.Match(encryptedData) {
		return string(encryptedData), nil
	}

	decryptedData, err := te.encryptionService.Decrypt(string(encryptedData))
	if err != nil {
		log.Error().Err(err).Msg("Error decrypting data")
		return "", err
	}

	token := string(decryptedData)
	return token, nil
}
