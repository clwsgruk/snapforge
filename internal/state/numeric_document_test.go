package state

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestDocumentReadersPreserveDynamicNumericIdentity(t *testing.T) {
	for _, reader := range []string{"reference", "latest"} {
		t.Run(reader, func(t *testing.T) {
			store := newTestStore(t)
			original := json.RawMessage(`{"empty":[],"id":9007199254740993,"material_fingerprint":"original","maximum":9223372036854775807,"optional":null}`)

			ref, err := store.CreateDocument(t.Context(), "repository_observation", "numeric", original)
			if err != nil {
				t.Fatalf("create document: %v", err)
			}

			var value map[string]any
			if reader == "reference" {
				err = store.ReadDocument(t.Context(), ref, &value)
			} else {
				var latest string

				latest, err = store.LatestDocument(t.Context(), "repository_observation", &value)
				if latest != ref {
					t.Errorf("latest reference = %q, want original %q", latest, ref)
				}
			}

			if err != nil {
				t.Fatalf("read dynamic document: %v", err)
			}

			id, ok := value["id"].(json.Number)
			if !ok || id.String() != "9007199254740993" {
				t.Errorf("projected identity = %T %v, want exact Number", value["id"], value["id"])
			}

			encoded, err := json.Marshal(value)
			if err != nil {
				t.Fatalf("encode projection: %v", err)
			}

			if !bytes.Equal(encoded, original) {
				t.Errorf("projection = %s, want original metadata %s", encoded, original)
			}
			// A caller may modify its projection without rewriting authoritative
			// source bytes, fingerprint, explicit null/empty fields or reference.
			value["id"] = json.Number("123")

			var retained json.RawMessage
			if err := store.ReadDocument(t.Context(), ref, &retained); err != nil {
				t.Fatalf("read original bytes: %v", err)
			}

			if !bytes.Equal(retained, original) {
				t.Errorf("read changed source bytes: %s", retained)
			}

			if err := store.Close(); err != nil {
				t.Fatalf("close before reopen: %v", err)
			}

			reopened, err := New(store.Root())
			if err != nil {
				t.Fatalf("reopen: %v", err)
			}

			t.Cleanup(func() {
				if err := reopened.Close(); err != nil {
					t.Errorf("close reopened store: %v", err)
				}
			})

			var after json.RawMessage

			latest, err := reopened.LatestDocument(t.Context(), "repository_observation", &after)
			if err != nil || latest != ref || !bytes.Equal(after, original) {
				t.Errorf("reopen changed original: ref=%q bytes=%s error=%v", latest, after, err)
			}
		})
	}
}

func TestDocumentReadersWrapDecodeErrors(t *testing.T) {
	for _, tc := range []struct {
		name   string
		latest bool
		prefix string
	}{
		{name: "reference", prefix: "decode document: "},
		{name: "latest", latest: true, prefix: "decode latest repository_observation document: "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newTestStore(t)

			ref, err := store.CreateDocument(t.Context(), "repository_observation", "invalid-type", json.RawMessage(`{"id":"wrong"}`))
			if err != nil {
				t.Fatalf("create document: %v", err)
			}

			var target struct {
				ID int64 `json:"id"`
			}

			if tc.latest {
				var latest string

				latest, err = store.LatestDocument(t.Context(), "repository_observation", &target)
				if latest != "" {
					t.Errorf("failed decode returned reference %q", latest)
				}
			} else {
				err = store.ReadDocument(t.Context(), ref, &target)
			}

			if err == nil || !strings.HasPrefix(err.Error(), tc.prefix) {
				t.Fatalf("reader error = %v, want prefix %q", err, tc.prefix)
			}

			if _, ok := errors.AsType[*json.UnmarshalTypeError](err); !ok {
				t.Errorf("reader error = %v, want wrapped JSON type error", err)
			}
		})
	}
}
