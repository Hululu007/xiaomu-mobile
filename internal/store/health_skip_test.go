package store

import (
	"fmt"
	"testing"
)

func TestSourceHealthLifecycleAndRevert(t *testing.T) {
	s := openTestStore(t)
	cur := fakeClock(s, 1000)

	if err := s.RecordSourceFailure("src-a"); err != nil {
		t.Fatalf("RecordSourceFailure 1: %v", err)
	}
	*cur += 10
	if err := s.RecordSourceFailure("src-a"); err != nil {
		t.Fatalf("RecordSourceFailure 2: %v", err)
	}
	h, found, err := s.GetSourceHealth("src-a")
	if err != nil || !found {
		t.Fatalf("GetSourceHealth: found=%v err=%v", found, err)
	}
	if h.ConsecutiveFailures != 2 || h.TotalFailures != 2 || h.LastFailureAt != 1010 {
		t.Fatalf("unexpected health after 2 failures: %+v", h)
	}

	// Revert undoes one failure penalty without dropping below zero.
	if err := s.RevertSourceFailure("src-a"); err != nil {
		t.Fatalf("RevertSourceFailure: %v", err)
	}
	h, _, _ = s.GetSourceHealth("src-a")
	if h.ConsecutiveFailures != 1 || h.TotalFailures != 1 {
		t.Fatalf("unexpected health after revert: %+v", h)
	}

	// A single success resets consecutive failures while preserving totals.
	*cur += 10
	if err := s.RecordSourceSuccess("src-a"); err != nil {
		t.Fatalf("RecordSourceSuccess: %v", err)
	}
	h, _, _ = s.GetSourceHealth("src-a")
	if h.ConsecutiveFailures != 0 || h.TotalSuccesses != 1 || h.TotalFailures != 1 || h.LastSuccessAt != 1020 {
		t.Fatalf("unexpected health after success: %+v", h)
	}

	all, err := s.ListSourceHealth()
	if err != nil || len(all) != 1 || all["src-a"].TotalSuccesses != 1 {
		t.Fatalf("ListSourceHealth = %+v, err=%v", all, err)
	}
}

func TestSkipMarkersRoundTripAndCap(t *testing.T) {
	s := openTestStore(t)
	cur := fakeClock(s, 2000)

	m := SkipMarker{
		ScopeKey: "site:示例剧\x00src-a",
		NameKey:  "示例剧",
		EntryKey: "src-a",
		IntroSec: 95.5,
		OutroSec: 120,
		Enabled:  true,
	}
	if err := s.PutSkipMarker(m); err != nil {
		t.Fatalf("PutSkipMarker: %v", err)
	}
	got, found, err := s.GetSkipMarker(m.ScopeKey)
	if err != nil || !found {
		t.Fatalf("GetSkipMarker: found=%v err=%v", found, err)
	}
	if got.IntroSec != 95.5 || got.OutroSec != 120 || !got.Enabled || got.EntryKey != "src-a" {
		t.Fatalf("unexpected skip marker: %+v", got)
	}

	// Updating same scope key toggles enabled and preserves values.
	m.Enabled = false
	*cur += 5
	if err := s.PutSkipMarker(m); err != nil {
		t.Fatalf("PutSkipMarker update: %v", err)
	}
	got, _, _ = s.GetSkipMarker(m.ScopeKey)
	if got.Enabled || got.IntroSec != 95.5 {
		t.Fatalf("after toggle: %+v", got)
	}

	if err := s.DeleteSkipMarker(m.ScopeKey); err != nil {
		t.Fatalf("DeleteSkipMarker: %v", err)
	}
	if _, found, err := s.GetSkipMarker(m.ScopeKey); err != nil || found {
		t.Fatalf("expected deleted marker to be absent: found=%v err=%v", found, err)
	}

	// Cap check.
	for i := 0; i < SkipMarkerLimit+4; i++ {
		*cur++
		if err := s.PutSkipMarker(SkipMarker{
			ScopeKey: fmt.Sprintf("site:show-%d\x00src", i),
			NameKey:  fmt.Sprintf("show-%d", i),
			IntroSec: 30,
			Enabled:  true,
		}); err != nil {
			t.Fatalf("PutSkipMarker %d: %v", i, err)
		}
	}
	var n int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM skip_markers").Scan(&n); err != nil || n != SkipMarkerLimit {
		t.Fatalf("skip_markers rows = %d err=%v, want %d", n, err, SkipMarkerLimit)
	}
}

func TestListLatenciesAndSourceMemories(t *testing.T) {
	s := openTestStore(t)
	if err := s.RecordLatency("src-1", 120, 1000); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordLatency("src-2", 45, 1001); err != nil {
		t.Fatal(err)
	}
	lat, err := s.ListLatencies()
	if err != nil || lat["src-1"] != 120 || lat["src-2"] != 45 {
		t.Fatalf("ListLatencies = %+v, err=%v", lat, err)
	}
	if err := s.PutSourceMemory(SourceMemory{
		NameKey: "示例剧", PreferredEntryKey: "src-2", PreferredLine: "主线路",
	}); err != nil {
		t.Fatal(err)
	}
	mems, err := s.ListSourceMemories()
	if err != nil || mems["示例剧"].PreferredEntryKey != "src-2" {
		t.Fatalf("ListSourceMemories = %+v, err=%v", mems, err)
	}
}
