package dashboard

import (
	"context"
	"errors"
	"net/http"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

var (
	errEvidenceMissing = errors.New("the verified snapshot has no matching repair evidence")
	errEvidenceReader  = errors.New("repair evidence client does not support bounded reads")
	errEvidenceChanged = errors.New("repair evidence differs from its published digest or size")
)

// Evidence verifies one public file at the displayed dashboard revision.
func (s *Source) Evidence(ctx context.Context, id, digest, sha string) ([]byte, error) {
	if !operation.ValidIdentifier(id) || !operation.ValidPayloadDigest(digest) {
		return nil, errEvidenceMissing
	}

	ctx, cancel := context.WithTimeout(ctx, databranch.ReadTimeout)
	defer cancel()

	client, err := s.clients.Client(ctx)
	if err != nil {
		return nil, err
	}

	revision, err := s.pinned(ctx, client, sha)
	if err != nil {
		return nil, err
	}

	ref, err := evidenceAt(revision.Dashboard, id, digest)
	if err != nil {
		return nil, err
	}

	bounded, ok := client.(interface {
		RawContentsBounded(context.Context, string, string, string, int64) ([]byte, error)
	})
	if !ok {
		return nil, errEvidenceReader
	}

	data, err := bounded.RawContentsBounded(ctx, s.reader.Repository, databranch.EvidencePath(id, ref.EventID, ref.Member), sha, int64(ref.Ref.Size))
	if err != nil {
		return nil, err
	}

	if len(data) != ref.Ref.Size || operation.PayloadDigest(data) != digest {
		return nil, errEvidenceChanged
	}

	return data, nil
}

func evidenceAt(dashboard databranch.Dashboard, id, digest string) (databranch.PublicEvidence, error) {
	for _, op := range dashboard.Operations {
		if op.ID != id || op.Kind != operation.KindRepair {
			continue
		}

		for _, file := range op.PublicEvidence {
			if file.Ref.Digest == digest && file.Validate() == nil {
				return file, nil
			}
		}
	}

	return databranch.PublicEvidence{}, errEvidenceMissing
}

func (h *BranchHandler) readEvidence(writer http.ResponseWriter, request *http.Request) {
	if h.evidence == nil {
		http.NotFound(writer, request)

		return
	}

	data, err := h.evidence(request.Context(), request.PathValue("operation"), request.PathValue("digest"), request.URL.Query().Get("revision"))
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
