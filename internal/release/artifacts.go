package release

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
)

const (
	workerBinary    = "snapforge-linux-amd64"
	dashboardBinary = "snapforge-dashboard-linux-amd64"
	checksumsFile   = "SHA256SUMS"
	manifestFile    = "release.json"
	metadataLimit   = 1 << 20
	binaryLimit     = 256 << 20
)

var (
	errArtifact = errors.New("release artifact is invalid")
	errImage    = errors.New("release image must match the expected registry repository and SHA-256 digest")
)

// Manifest records the exact worker binary and container image digests for installation.
type Manifest struct {
	Tag            string `json:"tag"`
	Revision       string `json:"revision"`
	SHA256         string `json:"sha256"`
	DashboardImage string `json:"dashboard_image"`
	AgentImage     string `json:"agent_image"`
}

// ImageReference reads a Buildx metadata file and returns its digest-qualified
// reference in the fixed Snapforge image repository.
func ImageReference(repository, kind, metadataPath string) (string, error) {
	if !operation.ValidRepository(repository) || (kind != "dashboard" && kind != "agent") {
		return "", errImage
	}

	data, err := workerprocess.ReadFile(metadataPath, metadataLimit)
	if err != nil {
		return "", fmt.Errorf("read Buildx metadata: %w", err)
	}

	var metadata struct {
		Digest string `json:"containerimage.digest"`
	}

	if err := json.Unmarshal(data, &metadata); err != nil {
		return "", fmt.Errorf("parse Buildx metadata: %w", err)
	}

	if !validDigest(metadata.Digest) {
		return "", errImage
	}

	return imageRepository(repository, kind) + "@" + metadata.Digest, nil
}

// Assemble validates the downloaded binaries and writes the release manifest
// and notes into their artifact directory.
func (s Source) Assemble(directory, dashboardImage, agentImage string) error {
	if err := s.validate(); err != nil {
		return err
	}

	binaries, err := verifiedBinaries(directory)
	if err != nil {
		return err
	}

	manifest := Manifest{
		Tag: s.Tag, Revision: s.Revision, SHA256: binaries[workerBinary],
		DashboardImage: dashboardImage, AgentImage: agentImage,
	}

	if !s.matchesManifest(manifest, binaries) {
		return errImage
	}

	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return fmt.Errorf("encode release manifest: %w", err)
	}

	if err := workerprocess.WriteFile(filepath.Join(directory, manifestFile), append(data, '\n')); err != nil {
		return fmt.Errorf("write release manifest: %w", err)
	}

	notes := fmt.Sprintf("Source revision `%s`\n\nDashboard image `%s`\n\nRepair agent image `%s`\n",
		s.Revision, dashboardImage, agentImage)

	if err := workerprocess.WriteFile(filepath.Join(directory, "release-notes.md"), []byte(notes)); err != nil {
		return fmt.Errorf("write release notes: %w", err)
	}

	return nil
}

func (s Source) expectedAssets(directory string) (map[string]string, error) {
	hashes, err := verifiedBinaries(directory)
	if err != nil {
		return nil, err
	}

	data, err := readReleaseFile(directory, manifestFile, metadataLimit)
	if err != nil {
		return nil, err
	}

	var manifest Manifest

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(&manifest); err != nil {
		return nil, fmt.Errorf("parse release manifest: %w", err)
	}

	if decoder.Decode(new(any)) != io.EOF || !s.matchesManifest(manifest, hashes) {
		return nil, fmt.Errorf("%w: release manifest", errArtifact)
	}

	hashes[manifestFile] = fmt.Sprintf("%x", sha256.Sum256(data))

	return hashes, nil
}

func (s Source) matchesManifest(m Manifest, hashes map[string]string) bool {
	return m.Tag == s.Tag && m.Revision == s.Revision && m.SHA256 == hashes[workerBinary] &&
		validImage(m.DashboardImage, s.Repository, "dashboard") && validImage(m.AgentImage, s.Repository, "agent")
}

func validImage(reference, repository, kind string) bool {
	digest, found := strings.CutPrefix(reference, imageRepository(repository, kind)+"@")

	return found && validDigest(digest)
}

func imageRepository(repository, kind string) string {
	return "ghcr.io/" + strings.ToLower(repository) + "-" + kind
}

func validDigest(value string) bool {
	hash, found := strings.CutPrefix(value, "sha256:")

	return found && hashPattern.MatchString(hash)
}

func verifiedBinaries(directory string) (map[string]string, error) {
	data, err := readReleaseFile(directory, checksumsFile, metadataLimit)
	if err != nil {
		return nil, err
	}

	expected, err := parseChecksums(data)
	if err != nil {
		return nil, err
	}

	for _, filename := range []string{workerBinary, dashboardBinary} {
		hash, err := hashBinary(directory, filename)
		if err != nil {
			return nil, err
		}

		if hash != expected[filename] {
			return nil, fmt.Errorf("%w: checksum mismatch for %s", errArtifact, filename)
		}
	}

	expected[checksumsFile] = fmt.Sprintf("%x", sha256.Sum256(data))

	return expected, nil
}

func parseChecksums(data []byte) (map[string]string, error) {
	entries := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	if len(entries) != 2 {
		return nil, fmt.Errorf("%w: expected two binary checksums", errArtifact)
	}

	hashes := make(map[string]string, len(entries))

	for _, entry := range entries {
		hash, file, ok := strings.Cut(entry, "  ")
		if !ok || !hashPattern.MatchString(hash) || (file != workerBinary && file != dashboardBinary) || hashes[file] != "" {
			return nil, fmt.Errorf("%w: unexpected binary checksum entry", errArtifact)
		}

		hashes[file] = hash
	}

	return hashes, nil
}

func hashBinary(directory, name string) (string, error) {
	path := filepath.Join(directory, name)
	if err := checkReleaseFile(path, binaryLimit); err != nil {
		return "", err
	}

	file, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("open %s: %w", name, err)
	}

	hash := sha256.New()
	size, readErr := io.Copy(hash, io.LimitReader(file, binaryLimit+1))

	if err := errors.Join(readErr, file.Close()); err != nil {
		return "", fmt.Errorf("hash %s: %w", name, err)
	}

	if size == 0 || size > binaryLimit {
		return "", fmt.Errorf("%w: unexpected size for %s", errArtifact, name)
	}

	return hex.EncodeToString(hash.Sum(nil)), nil
}

func readReleaseFile(directory, name string, limit int64) ([]byte, error) {
	path := filepath.Join(directory, name)
	if err := checkReleaseFile(path, limit); err != nil {
		return nil, err
	}

	data, err := workerprocess.ReadFile(path, limit)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", name, err)
	}

	return data, nil
}

func checkReleaseFile(path string, limit int64) error {
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("inspect release artifact: %w", err)
	}

	if !info.Mode().IsRegular() || info.Size() > limit {
		return fmt.Errorf("%w: %s must be a bounded regular file", errArtifact, filepath.Base(path))
	}

	return nil
}
