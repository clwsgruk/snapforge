package state

import "testing"

func newTestStore(t *testing.T) *Store {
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
