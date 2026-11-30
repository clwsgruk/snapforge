package remediation

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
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

const (
	maxCandidateZIPBytes   = 20 << 20
	maxCandidatePatchBytes = 16 << 20
	maxCandidateLogBytes   = 4*operation.MaxDiagnosticRunes + 1
	maxCandidateMembers    = 2 + 4*64 // Manifest, patch and at most 64 logs per validator.
)

func readCandidateArchive(filename string) (operation.RepairCandidate, []byte, string, error) {
	fail := func(err error) (operation.RepairCandidate, []byte, string, error) {
		return operation.RepairCandidate{}, nil, "", err
	}

	data, err := readCandidateFile(filename, maxCandidateZIPBytes)
	if err != nil {
		return fail(err)
	}

	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return fail(err)
	}

	if len(archive.File) < 2 || len(archive.File) > maxCandidateMembers {
		return fail(fmt.Errorf("%w: unexpected member count", errInvalidCandidateArchive))
	}

	members := make(map[string][]byte, len(archive.File))
	for _, member := range archive.File {
		_, duplicate := members[member.Name]
		if duplicate || !safeCandidateMember(member.Name) || !member.Mode().IsRegular() {
			return fail(fmt.Errorf("%w: unsafe or duplicate ZIP member", errInvalidCandidateArchive))
		}

		contents, err := readCandidateMember(member)
		if err != nil {
			return fail(err)
		}

		members[member.Name] = contents
	}

	manifest, err := operation.DecodeRepairCandidate(members[operation.RepairCandidateManifestPath])
	if err != nil {
		return fail(err)
	}

	patch := members[operation.RepairCandidatePatchPath]
	if len(patch) == 0 || digestBytes(patch) != manifest.PatchDigest {
		return fail(fmt.Errorf("%w: patch digest mismatch", errInvalidCandidateArchive))
	}

	expectedMembers := 2

	for _, validator := range manifest.Validators {
		for _, command := range validator.Commands {
			expectedMembers++

			log, exists := members[command.LogPath]
			if !exists || digestBytes(log) != command.LogDigest || !operation.IsDiagnostic(strings.TrimSuffix(string(log), "\n")) {
				return fail(fmt.Errorf("%w: invalid evidence for %s", errInvalidCandidateArchive, command.LogPath))
			}
		}
	}

	if len(members) != expectedMembers {
		return fail(fmt.Errorf("%w: unexpected members", errInvalidCandidateArchive))
	}

	return manifest, patch, digestBytes(data), nil
}

func readCandidateMember(member *zip.File) ([]byte, error) {
	limit := maxCandidateLogBytes

	switch member.Name {
	case operation.RepairCandidatePatchPath:
		limit = maxCandidatePatchBytes
	case operation.RepairCandidateManifestPath:
		limit = operation.MaxRepairCandidateBytes
	}

	if member.UncompressedSize64 > uint64(limit) {
		return nil, fmt.Errorf("%w: oversized ZIP member", errInvalidCandidateArchive)
	}

	reader, err := member.Open()
	if err != nil {
		return nil, err
	}

	return readBoundedCandidate(reader, limit)
}

func readCandidateFile(filename string, limit int) ([]byte, error) {
	file, err := os.Open(filename)
	if err != nil {
		return nil, err
	}

	return readBoundedCandidate(file, limit)
}

func readBoundedCandidate(reader io.ReadCloser, limit int) ([]byte, error) {
	data, readErr := io.ReadAll(io.LimitReader(reader, int64(limit)+1))
	if err := errors.Join(readErr, reader.Close()); err != nil {
		return nil, err
	}

	if len(data) > limit {
		return nil, fmt.Errorf("%w: contents exceed the size limit", errInvalidCandidateArchive)
	}

	return data, nil
}

func digestBytes(data []byte) string {
	digest := sha256.Sum256(data)

	return "sha256:" + hex.EncodeToString(digest[:])
}
