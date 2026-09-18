package state

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/harness"
)

func TestParseTimestamps(t *testing.T) {
	first := time.Date(2026, time.September, 18, 12, 0, 0, 123, time.UTC)
	second := first.Add(time.Hour)

	tests := []struct {
		name           string
		sources        [3]string
		want           [3]time.Time
		wantErrorField string
	}{
		{
			name:    "equal sources populate every destination",
			sources: [3]string{formatTimestamp(first), formatTimestamp(first), formatTimestamp(first)},
			want:    [3]time.Time{first, first, first},
		},
		{
			name:    "distinct sources",
			sources: [3]string{formatTimestamp(first), formatTimestamp(second), formatTimestamp(second.Add(time.Hour))},
			want:    [3]time.Time{first, second, second.Add(time.Hour)},
		},
		{
			name:    "empty optional sources",
			sources: [3]string{formatTimestamp(first), "", ""},
			want:    [3]time.Time{first},
		},
		{
			name:           "malformed first source",
			sources:        [3]string{"invalid", formatTimestamp(second), ""},
			wantErrorField: "first_at",
		},
		{
			name:           "malformed second source",
			sources:        [3]string{formatTimestamp(first), "invalid", ""},
			wantErrorField: "second_at",
		},
		{
			name:           "malformed optional source",
			sources:        [3]string{formatTimestamp(first), formatTimestamp(second), "invalid"},
			wantErrorField: "optional_at",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var got [3]time.Time

			err := parseTimestamps(
				timestampField{name: "first_at", source: tc.sources[0], target: &got[0]},
				timestampField{name: "second_at", source: tc.sources[1], target: &got[1]},
				timestampField{name: "optional_at", source: tc.sources[2], target: &got[2]},
			)
			if tc.wantErrorField != "" {
				if _, ok := errors.AsType[*time.ParseError](err); !ok {
					t.Fatalf("parseTimestamps() error = %v, want time.ParseError", err)
				}

				if !strings.Contains(err.Error(), "parse "+tc.wantErrorField+":") {
					t.Errorf("parseTimestamps() error = %v, want field %q", err, tc.wantErrorField)
				}

				return
			}

			if err != nil {
				t.Fatalf("parseTimestamps() failed: %v", err)
			}

			for i, want := range tc.want {
				if !got[i].Equal(want) {
					t.Errorf("timestamp[%d] = %v, want %v", i, got[i], want)
				}
			}
		})
	}
}

func TestFindingDefaultTimestampsRoundtrip(t *testing.T) {
	store := newTimestampTestStore(t)

	err := store.UpsertFinding(t.Context(), harness.Finding{ID: "finding", Repository: "owner/repo", Fingerprint: "fingerprint", ObservationRef: "observation"})
	if err != nil {
		t.Fatalf("UpsertFinding() failed: %v", err)
	}

	got, err := store.Finding(t.Context(), "finding")
	if err != nil {
		t.Fatalf("Finding() failed: %v", err)
	}

	if got.FirstSeenAt.IsZero() {
		t.Error("FirstSeenAt is zero")
	}

	if !got.LastSeenAt.Equal(got.FirstSeenAt) {
		t.Errorf("LastSeenAt = %v, want FirstSeenAt %v", got.LastSeenAt, got.FirstSeenAt)
	}

	if !got.ResolvedAt.IsZero() {
		t.Errorf("ResolvedAt = %v, want zero", got.ResolvedAt)
	}
}

func TestProposalDefaultTimestampsRoundtrip(t *testing.T) {
	store := newTimestampTestStore(t)

	err := store.UpsertFinding(t.Context(), harness.Finding{ID: "finding", Repository: "owner/repo", Fingerprint: "fingerprint", ObservationRef: "observation"})
	if err != nil {
		t.Fatalf("UpsertFinding() failed: %v", err)
	}

	err = store.SaveProposal(t.Context(), harness.Proposal{ID: "proposal", FindingID: "finding", ExecutionID: "execution", Repository: "owner/repo", Status: harness.ProposalPreparing})
	if err != nil {
		t.Fatalf("SaveProposal() failed: %v", err)
	}

	got, err := store.Proposal(t.Context(), "proposal")
	if err != nil {
		t.Fatalf("Proposal() failed: %v", err)
	}

	if got.CreatedAt.IsZero() {
		t.Error("CreatedAt is zero")
	}

	if !got.UpdatedAt.Equal(got.CreatedAt) {
		t.Errorf("UpdatedAt = %v, want CreatedAt %v", got.UpdatedAt, got.CreatedAt)
	}
}

func TestActionDefaultTimestampsRoundtrip(t *testing.T) {
	store := newTimestampTestStore(t)

	err := store.CreateActionItem(t.Context(), harness.ActionItem{ID: "action", Repository: "owner/repo", BindingHash: "binding", Nonce: "nonce"})
	if err != nil {
		t.Fatalf("CreateActionItem() failed: %v", err)
	}

	got, err := store.ActionItems(t.Context(), harness.ActionPending, 10)
	if err != nil {
		t.Fatalf("ActionItems() failed: %v", err)
	}

	if len(got) != 1 {
		t.Fatalf("ActionItems() count = %d, want 1", len(got))
	}

	if got[0].CreatedAt.IsZero() {
		t.Error("CreatedAt is zero")
	}

	if !got[0].ExpiresAt.IsZero() {
		t.Errorf("ExpiresAt = %v, want zero", got[0].ExpiresAt)
	}

	if !got[0].DecidedAt.IsZero() {
		t.Errorf("DecidedAt = %v, want zero", got[0].DecidedAt)
	}
}

func newTimestampTestStore(t *testing.T) *Store {
	t.Helper()

	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}

	t.Cleanup(func() {
		err := store.Close()
		if err != nil {
			t.Errorf("Close() failed: %v", err)
		}
	})

	return store
}
