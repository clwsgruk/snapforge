package state

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

// metricsPayload permits fixture-only corruption without changing schema or production pragmas.
func metricsPayload(t *testing.T, s *Store, id int64, payload string) {
	t.Helper()

	conn, err := s.db.Conn(t.Context())
	if err != nil {
		t.Fatalf("acquire corruption fixture connection: %v", err)
	}

	closeConn := sync.OnceValue(conn.Close)

	t.Cleanup(func() {
		if err := closeConn(); err != nil {
			t.Errorf("close fixture metadata resource: %v", err)
		}
	})

	if _, err = conn.ExecContext(t.Context(), `PRAGMA ignore_check_constraints=ON`); err != nil {
		t.Fatalf("enable corruption fixture constraints bypass: %v", err)
	}

	_, updateErr := conn.ExecContext(t.Context(), `UPDATE documents SET payload=? WHERE id=?`, payload, id)
	_, restoreErr := conn.ExecContext(t.Context(), `PRAGMA ignore_check_constraints=OFF`)

	closeErr := closeConn()
	if err = errors.Join(updateErr, restoreErr, closeErr); err != nil {
		t.Fatalf("replace fixture payload and restore connection policy: %v", err)
	}
}

func metricsInventory(t *testing.T, s *Store, payload string) {
	t.Helper()

	ref, err := s.SaveDocument(t.Context(), "repository_inventory", "current", map[string]any{})
	if err != nil {
		t.Fatalf("save inventory fixture: %v", err)
	}

	id, err := parseDocumentReference(ref)
	if err != nil {
		t.Fatalf("parse inventory fixture reference: %v", err)
	}

	metricsPayload(t, s, id, payload)
}

func metricsObservation(t *testing.T, s *Store, name, kind, payload string) {
	t.Helper()

	ref, err := s.CreateDocument(t.Context(), kind, name, map[string]any{})
	if err != nil {
		t.Fatalf("create observation fixture: %v", err)
	}

	id, err := parseDocumentReference(ref)
	if err != nil {
		t.Fatalf("parse observation fixture reference: %v", err)
	}

	metricsPayload(t, s, id, payload)

	if err = s.CacheDocument(t.Context(), "repository-observation", name, ref); err != nil {
		t.Fatalf("cache observation fixture: %v", err)
	}
}

func TestObservationMetricsCoverageAndHistoricalDefaults(t *testing.T) {
	const inventory = `{"collected_at":"2026-09-18T00:00:00Z","repositories":["alpha","beta","missing","alpha"]}`

	for _, tc := range []struct {
		name        string
		errors      string
		wantPartial int
	}{
		{name: "historical errors absent"},
		{name: "historical errors null", errors: `,"collector_errors":null`},
		{name: "empty errors", errors: `,"collector_errors":[]`},
		{name: "partial acquisition", errors: `,"collector_errors":[{"scope":"runs","message":"unavailable"}]`, wantPartial: 1},
		{name: "opaque historical error elements", errors: `,"collector_errors":[null,42,{"future":1e400}]`, wantPartial: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestStore(t)
			metricsInventory(t, s, inventory)
			// Offset ordering differs from lexical ordering; archived empty evidence is observed.
			metricsObservation(t, s, "alpha", "repository_observation", `{"collected_at":"2026-09-18T02:00:00+03:00","archived":true`+tc.errors+`}`)
			metricsObservation(t, s, "beta", "repository_observation", `{"collected_at":"2026-09-18T00:00:00.5Z"}`)
			metricsObservation(t, s, "removed", "not-an-observation", `broken old payload`)

			got, err := s.ObservationMetrics(t.Context())
			if err != nil {
				t.Fatalf("sample inventory coverage: %v", err)
			}

			oldest := time.Date(2026, 9, 17, 23, 0, 0, 0, time.UTC)
			newest := time.Date(2026, 9, 18, 0, 0, 0, 500000000, time.UTC)

			if !got.InventoryAvailable || got.Monitored != 3 || got.Observed != 2 || got.Missing != 1 || got.Partial != tc.wantPartial {
				t.Errorf("coverage=%+v; want available,3 monitored,2 observed,1 missing,%d partial", got, tc.wantPartial)
			}

			if !got.OldestCollectedAt.Equal(oldest) || !got.NewestCollectedAt.Equal(newest) {
				t.Errorf("bounds=%v/%v; want%v/%v", got.OldestCollectedAt, got.NewestCollectedAt, oldest, newest)
			}

			if !got.InventoryCollectedAt.Equal(time.Date(2026, 9, 18, 0, 0, 0, 0, time.UTC)) {
				t.Errorf("inventory time=%v", got.InventoryCollectedAt)
			}
		})
	}
}

func TestObservationMetricsMissingAndEmptyInventory(t *testing.T) {
	for _, tc := range []struct {
		name      string
		payload   string
		available bool
		monitored int
		missing   int
	}{
		{name: "missing inventory"},
		{name: "existing empty inventory", payload: `{"collected_at":"2026-09-18T00:00:00Z","repositories":[]}`, available: true},
		{name: "inventory with no observations", payload: `{"collected_at":"2026-09-18T00:00:00Z","repositories":["alpha"]}`, available: true, monitored: 1, missing: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestStore(t)
			if tc.payload != "" {
				metricsInventory(t, s, tc.payload)
			}

			metricsObservation(t, s, "removed", "repository_observation", `invalid old payload`)

			got, err := s.ObservationMetrics(t.Context())
			if err != nil {
				t.Fatalf("sample empty or missing inventory: %v", err)
			}

			if got.InventoryAvailable != tc.available || got.Monitored != tc.monitored || got.Missing != tc.missing || got.Observed != 0 || got.Partial != 0 {
				t.Errorf("sample=%+v; want available=%v monitored=%d missing=%d", got, tc.available, tc.monitored, tc.missing)
			}

			if !got.OldestCollectedAt.IsZero() || !got.NewestCollectedAt.IsZero() || got.InventoryCollectedAt.IsZero() == tc.available {
				t.Errorf("timestamp absence inconsistent: %+v", got)
			}
		})
	}
}

func TestObservationMetricsRejectsSelectedCorruption(t *testing.T) {
	for _, tc := range []struct {
		name            string
		inventory       string
		observation     string
		kind            string
		wantTypeError   bool
		wantSyntaxError bool
	}{
		{name: "malformed inventory", inventory: `{"repositories":`, wantSyntaxError: true},
		{name: "null inventory", inventory: `null`},
		{name: "inventory array", inventory: `[]`, wantTypeError: true},
		{name: "inventory timestamp absent", inventory: `{"repositories":[]}`},
		{name: "inventory timestamp invalid", inventory: `{"collected_at":"yesterday","repositories":[]}`},
		{name: "inventory repositories absent", inventory: `{"collected_at":"2026-09-18T00:00:00Z"}`},
		{name: "inventory repositories null", inventory: `{"collected_at":"2026-09-18T00:00:00Z","repositories":null}`},
		{name: "inventory repositories wrong type", inventory: `{"collected_at":"2026-09-18T00:00:00Z","repositories":{}}`},
		{name: "inventory name numeric", inventory: `{"collected_at":"2026-09-18T00:00:00Z","repositories":[42]}`, wantTypeError: true},
		{name: "inventory name null", inventory: `{"collected_at":"2026-09-18T00:00:00Z","repositories":[null]}`},
		{name: "observation malformed", observation: `invalid`, wantSyntaxError: true},
		{name: "observation null", observation: `null`},
		{name: "observation timestamp absent", observation: `{}`},
		{name: "observation timestamp null", observation: `{"collected_at":null}`},
		{name: "observation timestamp wrong type", observation: `{"collected_at":42}`, wantTypeError: true},
		{name: "observation timestamp invalid", observation: `{"collected_at":"tomorrow"}`},
		{name: "observation errors object", observation: `{"collected_at":"2026-09-18T00:00:00Z","collector_errors":{}}`, wantTypeError: true},
		{name: "wrong cache document kind", kind: "classification-evidence", observation: `{"collected_at":"2026-09-18T00:00:00Z"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestStore(t)

			inventory := tc.inventory
			if inventory == "" {
				inventory = `{"collected_at":"2026-09-18T00:00:00Z","repositories":["alpha"]}`
			}

			metricsInventory(t, s, inventory)

			if tc.observation != "" {
				kind := tc.kind
				if kind == "" {
					kind = "repository_observation"
				}

				metricsObservation(t, s, "alpha", kind, tc.observation)
			}

			got, err := s.ObservationMetrics(t.Context())
			if err == nil || got != (ObservationMetrics{}) {
				t.Fatalf("sample=%+v,error=%v; want zero failed sample", got, err)
			}

			if tc.wantTypeError {
				if _, ok := errors.AsType[*json.UnmarshalTypeError](err); !ok {
					t.Errorf("error=%v; want wrapped JSON type error", err)
				}
			}

			if tc.wantSyntaxError {
				if _, ok := errors.AsType[*json.SyntaxError](err); !ok {
					t.Errorf("error=%v; want wrapped JSON syntax error", err)
				}
			}

			if !tc.wantTypeError && !tc.wantSyntaxError && !errors.Is(err, errInvalidObservationMetrics) {
				t.Errorf("error=%v; want invalid selected evidence cause", err)
			}
		})
	}
}

func TestObservationMetricsRejectsDanglingMonitoredCache(t *testing.T) {
	s := newTestStore(t)
	metricsInventory(t, s, `{"collected_at":"2026-09-18T00:00:00Z","repositories":["alpha"]}`)

	conn, err := s.db.Conn(t.Context())
	if err != nil {
		t.Fatalf("acquire dangling-cache fixture connection: %v", err)
	}

	closeConn := sync.OnceValue(conn.Close)

	t.Cleanup(func() {
		if err := closeConn(); err != nil {
			t.Errorf("close fixture metadata resource: %v", err)
		}
	})
	// Simulate historical corruption on a fixture-only connection, restoring FK policy before reuse.
	if _, err = conn.ExecContext(t.Context(), `PRAGMA foreign_keys=OFF`); err != nil {
		t.Fatalf("disable fixture foreign keys: %v", err)
	}

	_, insertErr := conn.ExecContext(t.Context(), `INSERT INTO cache_entries(namespace,cache_key,document_id,updated_at) VALUES('repository-observation','alpha',999999,'now')`)
	_, restoreErr := conn.ExecContext(t.Context(), `PRAGMA foreign_keys=ON`)

	closeErr := closeConn()
	if err = errors.Join(insertErr, restoreErr, closeErr); err != nil {
		t.Fatalf("insert dangling cache and restore fixture foreign keys: %v", err)
	}

	got, err := s.ObservationMetrics(t.Context())
	if !errors.Is(err, errInvalidObservationMetrics) || got != (ObservationMetrics{}) {
		t.Errorf("dangling cache sample=%+v,error=%v", got, err)
	}
}

func TestObservationMetricsUncappedPopulationSurvivesRestart(t *testing.T) {
	root := t.TempDir()

	s, err := New(root)
	if err != nil {
		t.Fatalf("open restart fixture metadata: %v", err)
	}

	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Errorf("close fixture metadata resource: %v", err)
		}
	})

	const population = 1505

	names := make([]string, population)

	tx, err := s.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatalf("begin population fixture transaction: %v", err)
	}

	defer func() { _ = tx.Rollback() }()

	for i := range population {
		names[i] = fmt.Sprintf("repository-%04d", i)

		row, err := tx.ExecContext(t.Context(), `INSERT INTO documents(kind,document_key,created_at,updated_at,payload) VALUES('repository_observation',?,'now','now',?)`, names[i], `{"collected_at":"2026-09-18T00:00:00Z"}`)
		if err != nil {
			t.Fatalf("insert population observation: %v", err)
		}

		id, err := row.LastInsertId()
		if err != nil {
			t.Fatalf("read inserted observation identity: %v", err)
		}

		if _, err = tx.ExecContext(t.Context(), `INSERT INTO cache_entries(namespace,cache_key,document_id,updated_at) VALUES('repository-observation',?,?,'now')`, names[i], id); err != nil {
			t.Fatalf("cache population observation: %v", err)
		}
	}

	if err = tx.Commit(); err != nil {
		t.Fatalf("commit population fixture transaction: %v", err)
	}

	if _, err = s.SaveDocument(t.Context(), "repository_inventory", "current", map[string]any{"collected_at": "2026-09-18T00:00:00Z", "repositories": names}); err != nil {
		t.Fatalf("save population inventory: %v", err)
	}

	before, err := s.ObservationMetrics(t.Context())
	if err != nil {
		t.Fatalf("sample uncapped population before restart: %v", err)
	}

	if before.Monitored != population || before.Observed != population || before.Missing != 0 {
		t.Fatalf("uncapped sample=%+v", before)
	}

	if err = s.Close(); err != nil {
		t.Fatalf("close metadata before restart: %v", err)
	}

	s, err = New(root)
	if err != nil {
		t.Fatalf("reopen metadata after restart: %v", err)
	}

	after, err := s.ObservationMetrics(t.Context())
	if err != nil {
		t.Fatalf("sample uncapped population after restart: %v", err)
	}

	if after != before {
		t.Errorf("restart sample=%+v; want%+v", after, before)
	}
}

func TestObservationMetricsCancellationAndInfrastructureErrors(t *testing.T) {
	t.Run("canceled caller", func(t *testing.T) {
		s := newTestStore(t)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		got, err := s.ObservationMetrics(ctx)
		if !errors.Is(err, context.Canceled) || got != (ObservationMetrics{}) {
			t.Errorf("canceled sample=%+v,error=%v", got, err)
		}
	})
	t.Run("pool wait expires", func(t *testing.T) {
		s := newTestStore(t)
		for range 4 {
			conn, err := s.db.Conn(t.Context())
			if err != nil {
				t.Fatalf("hold pool fixture connection: %v", err)
			}

			t.Cleanup(func() {
				if err := conn.Close(); err != nil {
					t.Errorf("close fixture metadata resource: %v", err)
				}
			})
		}

		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()

		got, err := s.ObservationMetrics(ctx)
		if !errors.Is(err, context.DeadlineExceeded) || got != (ObservationMetrics{}) {
			t.Errorf("expired sample=%+v,error=%v", got, err)
		}
	})
	t.Run("closed database", func(t *testing.T) {
		s := newTestStore(t)
		if err := s.Close(); err != nil {
			t.Fatalf("close infrastructure-failure fixture database: %v", err)
		}

		got, err := s.ObservationMetrics(t.Context())
		if err == nil || got != (ObservationMetrics{}) {
			t.Errorf("closed sample=%+v,error=%v", got, err)
		}
	})
}

func TestObservationMetricsUsesConsistentReadSnapshot(t *testing.T) {
	s := newTestStore(t)
	metricsInventory(t, s, `{"collected_at":"2026-09-18T00:00:00Z","repositories":["alpha"]}`)
	metricsObservation(t, s, "alpha", "repository_observation", `{"collected_at":"2026-09-17T00:00:00Z"}`)
	metricsObservation(t, s, "beta", "repository_observation", `{"collected_at":"2026-09-16T00:00:00Z"}`)

	tx, err := s.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatalf("begin consistent snapshot transaction: %v", err)
	}

	defer func() { _ = tx.Rollback() }()

	var inventoryPayload string
	if err = tx.QueryRowContext(t.Context(), `SELECT payload FROM documents WHERE kind='repository_inventory'`).Scan(&inventoryPayload); err != nil {
		t.Fatalf("establish inventory read snapshot: %v", err)
	}
	// WAL writers commit while the original inventory/cache read snapshot remains owned.
	metricsObservation(t, s, "alpha", "repository_observation", `{"collected_at":"2027-01-01T00:00:00Z"}`)
	metricsInventory(t, s, `{"collected_at":"2027-01-01T00:00:00Z","repositories":["beta"]}`)

	previous, err := readObservationMetrics(t.Context(), tx)
	if err != nil {
		t.Fatalf("sample original inventory and cache snapshot: %v", err)
	}

	oldInventory := time.Date(2026, 9, 18, 0, 0, 0, 0, time.UTC)

	oldObservation := time.Date(2026, 9, 17, 0, 0, 0, 0, time.UTC)
	if previous.Monitored != 1 || previous.Observed != 1 || !previous.InventoryCollectedAt.Equal(oldInventory) || !previous.OldestCollectedAt.Equal(oldObservation) || !previous.NewestCollectedAt.Equal(oldObservation) {
		t.Errorf("mixed read snapshot=%+v", previous)
	}

	if err = tx.Commit(); err != nil {
		t.Fatalf("commit original read snapshot: %v", err)
	}

	current, err := s.ObservationMetrics(t.Context())
	if err != nil {
		t.Fatalf("sample current inventory and cache snapshot: %v", err)
	}

	if !current.InventoryCollectedAt.Equal(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)) || !current.NewestCollectedAt.Equal(time.Date(2026, 9, 16, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("current snapshot=%+v; want new beta inventory and beta observation", current)
	}
}

func TestObservationMetricsSelectsNewestInventoryWithExistingTieBreak(t *testing.T) {
	s := newTestStore(t)
	metricsInventory(t, s, `{"collected_at":"2026-09-18T00:00:00Z","repositories":["obsolete"]}`)

	if _, err := s.CreateDocument(t.Context(), "repository_inventory", "replacement", map[string]any{"collected_at": "2026-09-19T00:00:00Z", "repositories": []string{}}); err != nil {
		t.Fatalf("create replacement inventory fixture: %v", err)
	}

	if _, err := s.db.ExecContext(t.Context(), `UPDATE documents SET created_at='same' WHERE kind='repository_inventory'`); err != nil {
		t.Fatalf("set inventory selection tie: %v", err)
	}

	sample, err := s.ObservationMetrics(t.Context())
	if err != nil {
		t.Fatalf("sample newest inventory: %v", err)
	}

	if sample.Monitored != 0 || !sample.InventoryCollectedAt.Equal(time.Date(2026, 9, 19, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("latest inventory=%+v; want newest tied id", sample)
	}
}
