package repair

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
)

var errInvalidCandidateArchive = errors.New("invalid candidate archive")

func writeCandidateArchive(filename string, members []candidateMember) error {
	directory := filepath.Dir(filename)
	if err := os.MkdirAll(directory, 0o750); err != nil {
		return err
	}

	file, err := os.CreateTemp(directory, ".repair-candidate-*")
	if err != nil {
		return err
	}

	temporary := file.Name()
	defer func() { _ = os.Remove(temporary) }() // Rename removes it on success; cleanup is best effort otherwise.

	archive := zip.NewWriter(file)
	defer func() {
		_ = archive.Close() // The explicit close below determines a successful write.
		_ = file.Close()
	}()

	slices.SortFunc(members, func(left, right candidateMember) int { return strings.Compare(left.name, right.name) })

	seen := make(map[string]bool)

	for _, member := range members {
		if !safeCandidateMember(member.name) || seen[member.name] {
			return fmt.Errorf("%w: unsafe or duplicate member", errInvalidCandidateArchive)
		}

		seen[member.name] = true
		header := &zip.FileHeader{Name: member.name, Method: zip.Deflate}
		header.Modified = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
		header.SetMode(0o640)

		writer, err := archive.CreateHeader(header)
		if err != nil {
			return err
		}

		if _, err := writer.Write(member.data); err != nil {
			return err
		}
	}

	closeArchiveErr := archive.Close()

	closeFileErr := file.Close()
	if err := errors.Join(closeArchiveErr, closeFileErr); err != nil {
		return err
	}

	return os.Rename(temporary, filename)
}

func safeCandidateMember(name string) bool {
	return name != "" && !path.IsAbs(name) && path.Clean(name) == name && !strings.HasPrefix(name, "../") &&
		!strings.ContainsRune(name, '\x00')
}

// VerifyRepairCandidateBundle verifies the exact archive against the published
// repair envelope and returns the manifest and complete patch. Staging must
// still apply the patch at the pinned base and verify the tree and commit plan.
func VerifyRepairCandidateBundle(filename string, envelope operation.Envelope) (operation.RepairCandidate, []byte, error) {
	manifest, patch, digest, err := readCandidateArchive(filename)
	if err == nil {
		err = manifest.ValidateForEnvelope(envelope, digest)
	}

	if err != nil {
		return operation.RepairCandidate{}, nil, err
	}

	return manifest, patch, nil
}

func verifyCandidateArchive(filename string, want operation.RepairCandidate) error {
	manifest, _, _, err := readCandidateArchive(filename)
	if err != nil {
		return err
	}

	manifestJSON, err := manifest.Encode()
	if err != nil {
		return err
	}

	wantJSON, err := want.Encode()
	if err != nil {
		return err
	}

	if !bytes.Equal(manifestJSON, wantJSON) {
		return fmt.Errorf("%w: manifest differs from validated candidate", errInvalidCandidateArchive)
	}

	return nil
}

func readCandidateArchive(filename string) (operation.RepairCandidate, []byte, string, error) {
	data, err := workerprocess.ReadFile(filename, operation.MaxRepairCandidateZIPBytes)
	if err != nil {
		return operation.RepairCandidate{}, nil, "", fmt.Errorf("read candidate archive: %w", err)
	}

	bundle, err := operation.DecodeCandidateArchive(data)
	if err != nil {
		return operation.RepairCandidate{}, nil, "", err
	}

	return bundle.Manifest, bundle.Members[operation.RepairCandidatePatchPath], operation.PayloadDigest(data), nil
}
