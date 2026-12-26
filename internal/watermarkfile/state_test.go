package watermarkfile

import (
	"fmt"
	"testing"
	"time"
)

func TestStateLegacyCheckpointUpgradesWithoutReplayAndKeepsMonotonicFloor(t *testing.T) {
	t.Parallel()
	t0 := time.Date(2026, time.January, 15, 12, 0, 0, 0, time.UTC)
	state := State{
		StartTime: t0.Format(time.RFC3339Nano),
		Keys:      []string{DedupeKey("dev-a", t0.Format(time.RFC3339Nano))},
	}
	state.Normalize()
	seen := state.SeenSet()

	if state.IsNew(DedupeKey("dev-old", "2026-01-15T11:00:00Z"), t0.Add(-time.Hour), seen) {
		t.Fatal("pre-upgrade row older than legacy start_time was treated as new")
	}
	if state.IsNew(DedupeKey("dev-a", t0.Format(time.RFC3339Nano)), t0, seen) {
		t.Fatal("pre-upgrade row at legacy start_time was treated as new")
	}

	// Emit a newer call 30 minutes later; floor must stay at t0 (never move backward).
	tNew := t0.Add(30 * time.Minute)
	newKey := DedupeKey("dev-b", tNew.Format(time.RFC3339Nano))
	if !state.IsNew(newKey, tNew, seen) {
		t.Fatal("new call after legacy checkpoint was rejected")
	}
	state.Advance(newKey, tNew)
	state.Prune(DefaultWindow, DefaultMaxSeen)

	if state.Floor != t0.Format(time.RFC3339Nano) {
		t.Fatalf("Floor = %q, want legacy boundary %q", state.Floor, t0.Format(time.RFC3339Nano))
	}
	seen = state.SeenSet()
	if state.IsNew(DedupeKey("dev-old", "2026-01-15T11:00:00Z"), t0.Add(-time.Hour), seen) {
		t.Fatal("pre-upgrade row replayed after newer call advanced high water")
	}
	tLate := t0.Add(15 * time.Minute)
	if !state.IsNew(DedupeKey("dev-c", tLate.Format(time.RFC3339Nano)), tLate, seen) {
		t.Fatal("late call between legacy floor and new high water was rejected")
	}
}

func TestStatePruneBoundsByWindowAndMaxEntriesWithoutReplay(t *testing.T) {
	t.Parallel()
	base := time.Date(2026, time.January, 10, 0, 0, 0, 0, time.UTC)
	var state State

	// Add 10 calls spaced 1 hour apart; prune to a 4-hour window and max 3 entries.
	for i := range 10 {
		ts := base.Add(time.Duration(i) * time.Hour)
		state.Advance(DedupeKey(fmt.Sprintf("dev-%d", i), ts.Format(time.RFC3339Nano)), ts)
	}
	state.Prune(4*time.Hour, 3)

	if len(state.Seen) > 3 {
		t.Fatalf("len(Seen) = %d, want <= 3", len(state.Seen))
	}
	seen := state.SeenSet()
	for i := range 10 {
		ts := base.Add(time.Duration(i) * time.Hour)
		key := DedupeKey(fmt.Sprintf("dev-%d", i), ts.Format(time.RFC3339Nano))
		if state.IsNew(key, ts, seen) {
			t.Fatalf("previously emitted row %d (%s) replayed after prune", i, ts)
		}
	}
}

func TestStatePruneHandlesTimestampTieAtMaxEntriesBoundary(t *testing.T) {
	t.Parallel()
	t1 := time.Date(2026, time.January, 15, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, time.January, 15, 11, 0, 0, 0, time.UTC)
	var state State

	// Three calls at t1 and two at t2, capped to maxEntries=3:
	// keeping 1 of t1 + 2 of t2 would allow the evicted t1 calls to replay,
	// so Prune must advance Floor to t2 and drop all t1 calls.
	for i := range 3 {
		state.Advance(DedupeKey(fmt.Sprintf("early-%d", i), t1.Format(time.RFC3339Nano)), t1)
	}
	for i := range 2 {
		state.Advance(DedupeKey(fmt.Sprintf("late-%d", i), t2.Format(time.RFC3339Nano)), t2)
	}
	state.Prune(24*time.Hour, 3)

	if len(state.Seen) != 2 {
		t.Fatalf("len(Seen) = %d, want 2 after tie eviction", len(state.Seen))
	}
	if state.Floor != t2.Format(time.RFC3339Nano) {
		t.Fatalf("Floor = %q, want %q", state.Floor, t2.Format(time.RFC3339Nano))
	}
	seen := state.SeenSet()
	for i := range 3 {
		if state.IsNew(DedupeKey(fmt.Sprintf("early-%d", i), t1.Format(time.RFC3339Nano)), t1, seen) {
			t.Fatalf("evicted tie row early-%d replayed", i)
		}
	}
	for i := range 2 {
		if state.IsNew(DedupeKey(fmt.Sprintf("late-%d", i), t2.Format(time.RFC3339Nano)), t2, seen) {
			t.Fatalf("retained row late-%d replayed", i)
		}
	}
}

func TestStatePruneHandlesSingleTimestampOverflow(t *testing.T) {
	t.Parallel()
	ts := time.Date(2026, time.January, 15, 10, 0, 0, 0, time.UTC)
	var state State
	for i := range 5 {
		state.Advance(DedupeKey(fmt.Sprintf("dev-%d", i), ts.Format(time.RFC3339Nano)), ts)
	}
	state.Prune(24*time.Hour, 3)

	if len(state.Seen) != 0 {
		t.Fatalf("len(Seen) = %d, want 0 after single-timestamp overflow", len(state.Seen))
	}
	seen := state.SeenSet()
	for i := range 5 {
		if state.IsNew(DedupeKey(fmt.Sprintf("dev-%d", i), ts.Format(time.RFC3339Nano)), ts, seen) {
			t.Fatalf("overflowed row dev-%d replayed", i)
		}
	}
	next := ts.Add(time.Second)
	if !state.IsNew(DedupeKey("dev-next", next.Format(time.RFC3339Nano)), next, seen) {
		t.Fatal("row strictly after overflow timestamp was rejected")
	}
}
