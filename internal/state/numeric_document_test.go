package state

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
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

func numericDocumentTarget(kind string) any {
	switch kind {
	case "nil":
		return nil
	case "typed nil":
		var target *int

		return target
	case "nonpointer":
		return 1
	case "raw":
		return new(json.RawMessage)
	case "custom":
		return new(documentJSONCapture)
	default:
		return &struct {
			ID int64 `json:"id"`
		}{ID: 7}
	}
}

func TestDocumentReadersPreserveTargetAndErrorCompatibility(t *testing.T) {
	for _, reader := range []string{"reference", "latest"} {
		t.Run(reader, func(t *testing.T) {
			for _, tc := range []struct {
				name       string
				input      string
				targetKind string
			}{
				{name: "typed exact identity", input: `{"id":9007199254740993}`},
				{name: "typed null", input: `null`},
				{name: "raw", input: `{"id":9007199254740993,"optional":null}`, targetKind: "raw"},
				{name: "custom", input: `{"id":9007199254740993}`, targetKind: "custom"},
				{name: "nil", input: `1`, targetKind: "nil"},
				{name: "typed nil", input: `1`, targetKind: "typed nil"},
				{name: "nonpointer", input: `1`, targetKind: "nonpointer"},
				{name: "wrong field type", input: `{"id":"wrong"}`},
				{name: "decimal identity", input: `{"id":1.0}`},
				{name: "exponent identity", input: `{"id":1e3}`},
				{name: "identity overflow", input: `{"id":9223372036854775808}`},
			} {
				t.Run(tc.name, func(t *testing.T) {
					store := newTestStore(t)

					ref, err := store.CreateDocument(t.Context(), "repository_observation", "compatibility", json.RawMessage(tc.input))
					if err != nil {
						t.Fatalf("create document: %v", err)
					}

					baseline := numericDocumentTarget(tc.targetKind)
					baselineErr := json.Unmarshal([]byte(tc.input), baseline)
					target := numericDocumentTarget(tc.targetKind)
					prefix := "decode document: "

					if reader == "reference" {
						err = store.ReadDocument(t.Context(), ref, target)
					} else {
						prefix = "decode latest repository_observation document: "

						var latest string

						latest, err = store.LatestDocument(t.Context(), "repository_observation", target)
						if baselineErr != nil && latest != "" {
							t.Errorf("failed latest decode returned reference %q", latest)
						}
					}

					if baselineErr != nil {
						if err == nil || err.Error() != prefix+baselineErr.Error() || reflect.TypeOf(errors.Unwrap(err)) != reflect.TypeOf(baselineErr) {
							t.Fatalf("reader error = %T %v, want one prefix over %T %v", err, err, baselineErr, baselineErr)
						}
					} else if err != nil {
						t.Fatalf("reader error = %v, want nil", err)
					}

					baselineJSON, err := json.Marshal(baseline)
					if err != nil {
						t.Fatalf("encode baseline target: %v", err)
					}

					actualJSON, err := json.Marshal(target)
					if err != nil {
						t.Fatalf("encode reader target: %v", err)
					}

					if !bytes.Equal(actualJSON, baselineJSON) {
						t.Errorf("target = %s, want previous decoding %s", actualJSON, baselineJSON)
					}
				})
			}
		})
	}
}
