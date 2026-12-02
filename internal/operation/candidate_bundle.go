package operation

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// MaxRepairCandidateZIPBytes bounds a validated staging archive.
	MaxRepairCandidateZIPBytes = 20 << 20
	// MaxPublicPatchBytes bounds the exact validated patch.
	MaxPublicPatchBytes = 16 << 20
	maxCandidateMembers = 2 + 4*64
)

// CandidateBundle contains the validated manifest and exact public patch and
// command logs read from a digest-bound candidate archive.
type CandidateBundle struct {
	Manifest RepairCandidate
	Members  map[string][]byte
}

// DecodeCandidateBundle verifies the exact archive, patch and bounded redacted
// logs. The envelope identifies the accepted operation and validation attempt.
func DecodeCandidateBundle(data []byte, event Envelope) (CandidateBundle, error) {
	bundle, err := DecodeCandidateArchive(data)
	if err != nil {
		return CandidateBundle{}, err
	}

	if err := bundle.Manifest.ValidateForEnvelope(event, PayloadDigest(data)); err != nil {
		return CandidateBundle{}, err
	}

	if !PublicPatchSafe(bundle.Members[RepairCandidatePatchPath]) {
		return CandidateBundle{}, fmt.Errorf("%w: candidate patch contains unsafe bytes", ErrInvalid)
	}

	return bundle, nil
}

// DecodeCandidateArchive verifies the archive member shapes, manifest, exact
// patch and redacted logs. A caller staging or revising old evidence still
// verifies the full archive digest against its accepted validation envelope.
func DecodeCandidateArchive(data []byte) (CandidateBundle, error) {
	if len(data) == 0 || len(data) > MaxRepairCandidateZIPBytes {
		return CandidateBundle{}, fmt.Errorf("%w: oversized or empty candidate archive", ErrInvalid)
	}

	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(archive.File) < 2 || len(archive.File) > maxCandidateMembers {
		return CandidateBundle{}, fmt.Errorf("%w: invalid candidate archive", ErrInvalid)
	}

	members, err := readCandidateBundleMembers(archive.File)
	if err != nil {
		return CandidateBundle{}, err
	}

	manifest, err := DecodeRepairCandidate(members[RepairCandidateManifestPath])
	if err != nil {
		return CandidateBundle{}, err
	}

	patch := members[RepairCandidatePatchPath]
	if len(patch) == 0 || PayloadDigest(patch) != manifest.PatchDigest {
		return CandidateBundle{}, fmt.Errorf("%w: candidate patch has an invalid digest", ErrInvalid)
	}

	if err := checkCandidateBundleLogs(manifest, members); err != nil {
		return CandidateBundle{}, err
	}

	return CandidateBundle{Manifest: manifest, Members: members}, nil
}

func readCandidateBundleMembers(files []*zip.File) (map[string][]byte, error) {
	members := make(map[string][]byte, len(files))
	for _, member := range files {
		_, seen := members[member.Name]
		limit := MaxPublicEvidenceLogBytes

		switch {
		case member.Name == RepairCandidateManifestPath:
			limit = MaxRepairCandidateBytes
		case member.Name == RepairCandidatePatchPath:
			limit = MaxPublicPatchBytes
		case !repairEvidenceLog.MatchString(member.Name):
			return nil, fmt.Errorf("%w: unexpected candidate member", ErrInvalid)
		}

		if seen || !member.Mode().IsRegular() || member.UncompressedSize64 > uint64(limit) {
			return nil, fmt.Errorf("%w: duplicate, nonregular or oversized candidate member", ErrInvalid)
		}

		reader, err := member.Open()
		if err != nil {
			return nil, err
		}

		body, readErr := io.ReadAll(io.LimitReader(reader, int64(limit)+1))

		closeErr := reader.Close()
		if readErr != nil || closeErr != nil || len(body) > limit {
			return nil, fmt.Errorf("%w: cannot read candidate member", ErrInvalid)
		}

		members[member.Name] = body
	}

	return members, nil
}

func checkCandidateBundleLogs(candidate RepairCandidate, members map[string][]byte) error {
	expected := 2
	for _, validator := range candidate.Validators {
		expected += len(validator.Commands)
		if slices.ContainsFunc(validator.Commands, func(command RepairCommandEvidence) bool {
			log, exists := members[command.LogPath]

			return !exists || PayloadDigest(log) != command.LogDigest || !PublicLogSafe(log)
		}) {
			return fmt.Errorf("%w: invalid candidate log evidence", ErrInvalid)
		}
	}

	if len(members) != expected {
		return fmt.Errorf("%w: unexpected candidate evidence members", ErrInvalid)
	}

	return nil
}

// PublicLogSafe verifies that a public log already passed bounded redaction.
func PublicLogSafe(log []byte) bool {
	return len(log) <= MaxPublicEvidenceLogBytes && IsDiagnostic(strings.TrimSuffix(string(log), "\n"))
}

// PublicPatchSafe checks credential-shaped values and non-text controls
// without transforming an exact validated Git patch.
func PublicPatchSafe(patch []byte) bool {
	if len(patch) == 0 || len(patch) > MaxPublicPatchBytes || !utf8.Valid(patch) {
		return false
	}

	text := string(patch)
	for _, r := range text {
		if (unicode.IsControl(r) && r != '\n' && r != '\t' && r != '\r') || defaultIgnorable(r) {
			return false
		}
	}

	return !privateKey.MatchString(text) && !githubToken.MatchString(text) && !providerToken.MatchString(text) &&
		!awsAccessKey.MatchString(text) && !jsonWebToken.MatchString(text) && !bearerToken.MatchString(text) &&
		!credentialAssignment.MatchString(text) && !jsonSecret.MatchString(text)
}
