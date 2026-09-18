package collection

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

var (
	errInventoryUnavailable   = errors.New("inventory unavailable")
	errObservationUnavailable = errors.New("observation unavailable")
	errPublicationUnavailable = errors.New("publication unavailable")
)

type observationStore struct {
	fail  string
	saved []string
}

func (s *observationStore) SaveDocument(context.Context, string, string, any) (string, error) {
	s.saved = append(s.saved, "inventory")
	if s.fail == "inventory" {
		return "", errInventoryUnavailable
	}

	return "inventory-ref", nil
}

func (s *observationStore) CreateDocument(context.Context, string, string, any) (string, error) {
	s.saved = append(s.saved, "observation")
	if s.fail == "observation" {
		return "", errObservationUnavailable
	}

	return "observation-ref", nil
}

func (s *observationStore) CacheDocument(context.Context, string, string, string) error {
	s.saved = append(s.saved, "publication")
	if s.fail == "publication" {
		return errPublicationUnavailable
	}

	return nil
}

type observationGateway struct{}

func (observationGateway) Get(_ context.Context, path string, target any) error {
	if strings.Contains(path, "/contents/") {
		return json.Unmarshal([]byte(`{"content":"org: snapcrafters\nrepos:\n  - name: example\n"}`), target)
	}

	return json.Unmarshal([]byte(`{"archived":true}`), target)
}
func (observationGateway) JobLog(context.Context, string, string) (string, error) { return "", nil }

func TestCollectionUsesInjectedPersistenceAndReportsFailures(t *testing.T) {
	for _, failure := range []string{"", "inventory", "observation", "publication"} {
		t.Run("failure="+failure, func(t *testing.T) {
			store := &observationStore{fail: failure}
			s := New(observationGateway{}, store)

			_, err := s.DiscoverRepositories(t.Context(), Options{TokenatorRepository: "snapcrafters/tokenator", TokenatorPath: "tokenator.yaml"})
			if (err != nil) != (failure == "inventory") {
				t.Fatalf("inventory error=%v failure=%s", err, failure)
			}

			ref, err := s.CollectRepository(t.Context(), Options{}, "snapcrafters/example")

			wantError := failure == "observation" || failure == "publication"
			if (err != nil) != wantError || (!wantError && ref != "observation-ref") {
				t.Fatalf("observation ref=%q error=%v failure=%s", ref, err, failure)
			}

			if failure == "observation" && strings.Contains(strings.Join(store.saved, ","), "publication") {
				t.Fatalf("failed observation was published: %v", store.saved)
			}
		})
	}
}
