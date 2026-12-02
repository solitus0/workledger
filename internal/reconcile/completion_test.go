package reconcile

import (
	"fmt"
	"testing"
	"time"

	"github.com/solitus0/workledger/internal/worklogs"
)

func TestListPlansByIDPrefixIsBoundedAndNewestFirst(t *testing.T) {
	store := newTestStore(t)
	defer store.Close()

	for i := 0; i < 105; i++ {
		id := fmt.Sprintf("plan-%03d", i)
		createdAt := time.Date(2026, 5, 1, 0, 0, i, 0, time.UTC).Format(time.RFC3339)
		if _, err := store.DB().Exec(
			`INSERT INTO saved_plans(id, plan_direction, adapter_family, config_fingerprint, window_from_utc, window_to_utc, created_at, aggregate_status) VALUES(?, 'push', 'clockify', 'fingerprint', '2026-05-01T00:00:00Z', '2026-05-01T23:59:59Z', ?, 'ready')`,
			id,
			createdAt,
		); err != nil {
			t.Fatalf("seed plan %d: %v", i, err)
		}
	}

	items, err := NewService(store).ListPlansByIDPrefix("PLAN-", 100)
	if err != nil {
		t.Fatalf("list plan candidates: %v", err)
	}
	if len(items) != 100 {
		t.Fatalf("expected bounded 100 candidates, got %d", len(items))
	}
	if items[0].ID != "plan-104" || items[99].ID != "plan-005" {
		t.Fatalf("expected newest-first candidates, first=%s last=%s", items[0].ID, items[99].ID)
	}
}

func TestListPlansInCreatedWindowUsesHalfOpenBoundsAndLimit(t *testing.T) {
	store := newTestStore(t)
	defer store.Close()

	for id, createdAt := range map[string]string{
		"before": "2026-04-30T23:59:59Z",
		"from":   "2026-05-01T00:00:00Z",
		"inside": "2026-05-07T23:59:59Z",
		"to":     "2026-05-08T00:00:00Z",
		"after":  "2026-05-08T00:00:01Z",
	} {
		if _, err := store.DB().Exec(
			`INSERT INTO saved_plans(id, plan_direction, adapter_family, config_fingerprint, window_from_utc, window_to_utc, created_at, aggregate_status) VALUES(?, 'push', 'clockify', 'fingerprint', '2026-05-01T00:00:00Z', '2026-05-01T23:59:59Z', ?, 'ready')`,
			id,
			createdAt,
		); err != nil {
			t.Fatalf("seed plan %s: %v", id, err)
		}
	}

	service := NewService(store)
	window, err := worklogs.LocalDateWindow(mustTime("2026-05-01T00:00:00Z"), mustTime("2026-05-07T00:00:00Z"), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	items, err := service.ListPlansInCreatedWindow(window, 100)
	if err != nil {
		t.Fatalf("list plans in range: %v", err)
	}
	if len(items) != 2 || items[0].ID != "inside" || items[1].ID != "from" {
		t.Fatalf("expected half-open newest-first range, got %#v", items)
	}

	limited, err := service.ListPlansInCreatedWindow(window, 1)
	if err != nil {
		t.Fatalf("list bounded plans in range: %v", err)
	}
	if len(limited) != 1 || limited[0].ID != "inside" {
		t.Fatalf("expected newest bounded result, got %#v", limited)
	}
}

func TestListPlansInCreatedWindowFiltersSplitDatesInSQL(t *testing.T) {
	store := newTestStore(t)
	defer store.Close()
	for id, createdAt := range map[string]string{
		"first":   "2010-03-04T12:30:00Z",
		"gap":     "2010-03-04T13:30:00Z",
		"resumed": "2010-03-04T15:30:00Z",
		"next":    "2010-03-04T16:00:00Z",
	} {
		if _, err := store.DB().Exec(
			`INSERT INTO saved_plans(id, plan_direction, adapter_family, config_fingerprint, window_from_utc, window_to_utc, created_at, aggregate_status)
			 VALUES(?, 'push', 'clockify', 'fingerprint', '2010-03-03T13:00:00Z', '2010-03-04T12:59:59Z', ?, 'ready')`,
			id, createdAt,
		); err != nil {
			t.Fatal(err)
		}
	}
	// A temporary view makes reading the gap row fail, so filtering in Go
	// after an unbounded query cannot pass this test.
	store.DB().SetMaxOpenConns(1)
	if _, err := store.DB().Exec(`CREATE TEMP VIEW saved_plans AS
		SELECT CASE WHEN id = 'gap' THEN abs(-9223372036854775808) ELSE adapter_family END AS adapter_family,
		       saved_plans.*
		FROM main.saved_plans`); err != nil {
		t.Fatal(err)
	}

	location, err := time.LoadLocation("Antarctica/Casey")
	if err != nil {
		t.Fatal(err)
	}
	date := time.Date(2010, 3, 4, 0, 0, 0, 0, time.UTC)
	window, err := worklogs.LocalDateWindow(date, date, location)
	if err != nil {
		t.Fatal(err)
	}
	service := NewService(store)
	items, err := service.ListPlansInCreatedWindow(window, 0)
	if err != nil || len(items) != 2 || items[0].ID != "resumed" || items[1].ID != "first" {
		t.Fatalf("split-date list: %+v, %v", items, err)
	}
	limited, err := service.ListPlansInCreatedWindow(window, 1)
	if err != nil || len(limited) != 1 || limited[0].ID != "resumed" {
		t.Fatalf("global limit across both spans: %+v, %v", limited, err)
	}
	if _, err := service.ListPlans(); err == nil {
		t.Fatal("fixture did not detect the gap row in an unbounded query")
	}
}
