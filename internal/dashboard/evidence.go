package dashboard

import (
	"context"
	"errors"
	"net/http"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

var (
	errEvidenceMissing = errors.New("the verified snapshot has no matching repair evidence")
	errEvidenceReader  = errors.New("repair evidence client does not support bounded reads")
	errEvidenceChanged = errors.New("repair evidence differs from its published digest or size")
)

// Evidence reads one public file by its operation and digest. Only the cached
// publisher-verified snapshot supplies the repository path and commit SHA.
func (s *Source) Evidence(ctx context.Context, id, digest string) ([]byte, error) {
	if !operation.ValidIdentifier(id) || !operation.ValidPayloadDigest(digest) {
		return nil, errEvidenceMissing
	}

	sha, ref, err := s.evidenceAt(id, digest)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(ctx, databranch.ReadTimeout)
	defer cancel()

	client, err := s.clients.Client(ctx)
	if err != nil {
		return nil, err
	}

	bounded, ok := client.(interface {
		RawContentsBounded(context.Context, string, string, string, int64) ([]byte, error)
	})
	if !ok {
		return nil, errEvidenceReader
	}

	data, err := bounded.RawContentsBounded(ctx, s.reader.Repository, operation.EvidencePath(id, ref.EventID, ref.Member), sha, int64(ref.Ref.Size))
	if err != nil {
		return nil, err
	}

	if len(data) != ref.Ref.Size || operation.PayloadDigest(data) != digest {
		return nil, errEvidenceChanged
	}

	return data, nil
}

func (s *Source) evidenceAt(id, digest string) (string, snapshot.PublicEvidence, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.cached == nil || !s.cached.Trusted {
		return "", snapshot.PublicEvidence{}, errEvidenceMissing
	}

	for _, op := range s.cached.Dashboard.Operations {
		if op.ID != id || op.Kind != operation.KindRepair {
			continue
		}

		for _, file := range op.PublicEvidence {
			if file.Ref.Digest == digest && file.Validate() == nil {
				return s.cached.SHA, file, nil
			}
		}
	}

	return "", snapshot.PublicEvidence{}, errEvidenceMissing
}

func (h *BranchHandler) readEvidence(writer http.ResponseWriter, request *http.Request) {
	if h.evidence == nil {
		http.NotFound(writer, request)

		return
	}

	data, err := h.evidence(request.Context(), request.PathValue("operation"), request.PathValue("digest"))
	if errors.Is(err, errEvidenceMissing) {
		http.NotFound(writer, request)

		return
	}

	if err != nil {
		http.Error(writer, "The published evidence could not be verified.", http.StatusBadGateway)

		return
	}

	writer.Header().Set("Content-Type", "text/plain; charset=utf-8")
	writer.Header().Set("X-Content-Type-Options", "nosniff")
	writer.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	_, _ = writer.Write(data) // The verified response may be abandoned by the browser.
}
