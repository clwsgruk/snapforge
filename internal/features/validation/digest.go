package validation

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
)

func fileDigest(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}

	hash := sha256.New()
	_, copyErr := io.Copy(hash, file)
	closeErr := file.Close()

	if copyErr != nil {
		return "", copyErr
	}

	if closeErr != nil {
		return "", closeErr
	}

	return "sha256:" + hex.EncodeToString(hash.Sum(nil)), nil
}

func requireSnapDigest(path string) (string, error) {
	digest, err := fileDigest(path)
	if err != nil {
		return "", fmt.Errorf("hash native validation snap: %w", err)
	}

	return digest, nil
}
