package databranch

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"

	"github.com/clwsgruk/snapforge/internal/operation"
)

// ScanInventoryPin binds every attempt of a run to its original inventory.
type ScanInventoryPin struct {
	Inventory    operation.ScanInventory `json:"inventory"`
	Repositories []string                `json:"repositories"`
}

// ScanInventoryPath locates the run's immutable inventory binding.
func ScanInventoryPath(runID int64) string {
	return fmt.Sprintf("runs/%d/inventory.json", runID)
}

// ScanEnvelopePath locates the original scan producer's coverage manifest.
func ScanEnvelopePath(runID int64, attempt int) string {
	return fmt.Sprintf("runs/%d/attempts/%d/scan/envelope.json", runID, attempt)
}

// ScanObservationsPath locates the exact repository payloads for a scan attempt.
func ScanObservationsPath(runID int64, attempt int) string {
	return fmt.Sprintf("runs/%d/attempts/%d/scan/observations.zip", runID, attempt)
}

var errScanArchive = errors.New("invalid scan observations archive")

// PackScanObservations verifies the members of the scan upload against its
// decoded manifest. It repacks only verified repository bytes, in manifest
// order and using publisher-generated ZIP headers, for one atomic publication.
func PackScanObservations(refs []operation.ScanRepositoryRef, files map[string]*zip.File) ([]byte, []operation.RepositoryScan, error) {
	var archive bytes.Buffer

	w := zip.NewWriter(&archive)

	results, err := readScanMembers(refs, files, w)
	if err != nil {
		return nil, nil, err
	}

	if err := w.Close(); err != nil {
		return nil, nil, fmt.Errorf("close scan observations archive: %w", err)
	}

	if archive.Len() > operation.MaxScanResultBytes {
		return nil, nil, fmt.Errorf("%w: compressed archive exceeds scan limit", errScanArchive)
	}

	return archive.Bytes(), results, nil
}

// ReadScanAttempt reads the manifest and bounded repository archive at the
// caller's pinned revision and verifies the run coordinates and producer digest.
func ReadScanAttempt(run operation.Run, payloadDigest string, read func(string) ([]byte, error)) (operation.Envelope, []operation.RepositoryScan, error) {
	payload, err := read(ScanEnvelopePath(run.ID, run.Attempt))
	if err != nil {
		return operation.Envelope{}, nil, err
	}

	if operation.PayloadDigest(payload) != payloadDigest {
		return operation.Envelope{}, nil, fmt.Errorf("%w: scan envelope digest differs from the receipt", errScanArchive)
	}

	event, err := operation.Decode(payload)
	if err != nil {
		return operation.Envelope{}, nil, fmt.Errorf("decode archived scan: %w", err)
	}

	if event.Run == nil || event.Run.Repository != run.Repository || event.Run.Workflow != run.Workflow ||
		event.Run.ID != run.ID || event.Run.Attempt != run.Attempt || event.ScanResult == nil {
		return operation.Envelope{}, nil, fmt.Errorf("%w: scan envelope belongs to another run or attempt", errScanArchive)
	}

	data, err := read(ScanObservationsPath(run.ID, run.Attempt))
	if err != nil {
		return operation.Envelope{}, nil, err
	}

	results, err := decodeScanObservations(data, event.ScanResult.Repositories)
	if err != nil {
		return operation.Envelope{}, nil, err
	}

	return event, results, nil
}

func decodeScanObservations(data []byte, refs []operation.ScanRepositoryRef) ([]operation.RepositoryScan, error) {
	// MaxScanResultBytes includes one MiB beyond the bounded repository
	// payloads, sufficient for the ZIP headers of all 512 permissible members.
	if len(data) > operation.MaxScanResultBytes {
		return nil, fmt.Errorf("%w: compressed archive exceeds scan limit", errScanArchive)
	}

	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errScanArchive, err)
	}

	if len(reader.File) != len(refs) {
		return nil, fmt.Errorf("%w: member count differs from the manifest", errScanArchive)
	}

	files := make(map[string]*zip.File, len(reader.File))
	for _, file := range reader.File {
		files[file.Name] = file
	}

	return readScanMembers(refs, files, nil)
}

func readScanMembers(refs []operation.ScanRepositoryRef, files map[string]*zip.File, writer *zip.Writer) ([]operation.RepositoryScan, error) {
	if len(refs) > operation.MaxScanRepositories || len(refs) != len(files) {
		return nil, fmt.Errorf("%w: unexpected repository member count", errScanArchive)
	}

	seen := make(map[string]bool, len(refs))
	results := make([]operation.RepositoryScan, 0, len(refs))

	for _, ref := range refs {
		path := ref.Path()
		if seen[path] {
			return nil, fmt.Errorf("%w: duplicate repository %s", errScanArchive, ref.Repository)
		}

		seen[path] = true

		data, err := scanMemberBytes(files[path], path)
		if err != nil {
			return nil, err
		}

		result, err := operation.DecodeScanRepository(data, ref)
		if err != nil {
			return nil, fmt.Errorf("%w: repository %s: %w", errScanArchive, ref.Repository, err)
		}

		if err := writeScanMember(writer, path, data); err != nil {
			return nil, err
		}

		results = append(results, result)
	}

	return results, nil
}

func scanMemberBytes(file *zip.File, path string) ([]byte, error) {
	if file == nil || file.Name != path || !file.Mode().IsRegular() || file.UncompressedSize64 > operation.MaxRepositoryScanBytes {
		return nil, fmt.Errorf("%w: missing, invalid or oversized member %s", errScanArchive, path)
	}

	r, err := file.Open()
	if err != nil {
		return nil, fmt.Errorf("%w: open member: %w", errScanArchive, err)
	}

	data, readErr := io.ReadAll(io.LimitReader(r, operation.MaxRepositoryScanBytes+1))

	closeErr := r.Close()
	if err := errors.Join(readErr, closeErr); err != nil {
		return nil, fmt.Errorf("%w: read member: %w", errScanArchive, err)
	}

	if len(data) > operation.MaxRepositoryScanBytes {
		return nil, fmt.Errorf("%w: oversized member %s", errScanArchive, path)
	}

	return data, nil
}

func writeScanMember(writer *zip.Writer, path string, data []byte) error {
	if writer == nil {
		return nil
	}

	member, err := writer.Create(path)
	if err != nil {
		return fmt.Errorf("create scan archive member: %w", err)
	}

	if _, err := member.Write(data); err != nil {
		return fmt.Errorf("write scan archive member: %w", err)
	}

	return nil
}
