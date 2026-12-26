package watermarkfile

import (
	"cmp"
	"slices"
	"time"
)

const (
	// DefaultWindow is the lookback window behind the latest emitted start time
	// kept to catch late-completing call records without replaying old history.
	DefaultWindow = 72 * time.Hour
	// DefaultMaxSeen caps the number of deduplication entries stored per checkpoint.
	DefaultMaxSeen = 4096
)

// SeenEntry pairs an emitted deduplication key with its parsed event start time.
type SeenEntry struct {
	Key       string `json:"key"`
	StartTime string `json:"start_time"`
}

// State holds the latest checkpoint time, the monotonic floor below which older
// records are ignored, and the bounded set of emitted keys at or above Floor.
type State struct {
	StartTime string      `json:"start_time"`
	Keys      []string    `json:"keys"`
	Floor     string      `json:"floor,omitempty"`
	Seen      []SeenEntry `json:"seen,omitempty"`
}

// DedupeKey combines a device ID and the original timestamp text.
func DedupeKey(deviceID, startTime string) string { return deviceID + "\x00" + startTime }

// Normalize upgrades a pre-window checkpoint (start_time and keys only) in place
// so its floor starts at StartTime and pre-upgrade rows older than StartTime are
// never replayed.
func (s *State) Normalize() {
	if s.Floor != "" || len(s.Seen) > 0 || s.StartTime == "" {
		return
	}
	s.Floor = s.StartTime
	if len(s.Keys) == 0 {
		return
	}
	s.Seen = make([]SeenEntry, 0, len(s.Keys))
	for _, key := range s.Keys {
		s.Seen = append(s.Seen, SeenEntry{Key: key, StartTime: s.StartTime})
	}
}

// SeenSet returns every deduplication key recorded in the checkpoint.
func (s State) SeenSet() map[string]struct{} {
	seen := make(map[string]struct{}, len(s.Seen)+len(s.Keys))
	for _, entry := range s.Seen {
		seen[entry.Key] = struct{}{}
	}
	for _, key := range s.Keys {
		seen[key] = struct{}{}
	}
	return seen
}

// IsNew reports whether the row is unseen and at or after the checkpoint floor.
// Call it on the state from before the collection pass, not the state being advanced.
func (s State) IsNew(key string, start time.Time, seen map[string]struct{}) bool {
	if _, duplicate := seen[key]; duplicate {
		return false
	}
	bound := s.Floor
	if bound == "" && len(s.Seen) == 0 {
		bound = s.StartTime
	}
	if bound == "" {
		return true
	}
	floor, err := time.Parse(time.RFC3339Nano, bound)
	return err != nil || !start.Before(floor)
}

// Advance records an emitted row and advances StartTime and Keys when start is
// at or after the current latest start time.
func (s *State) Advance(key string, start time.Time) {
	ts := start.Format(time.RFC3339Nano)
	s.Seen = append(s.Seen, SeenEntry{Key: key, StartTime: ts})
	if s.StartTime == "" {
		s.StartTime, s.Keys = ts, []string{key}
		return
	}
	checkpoint, err := time.Parse(time.RFC3339Nano, s.StartTime)
	if err != nil || start.After(checkpoint) {
		s.StartTime, s.Keys = ts, []string{key}
		return
	}
	if start.Equal(checkpoint) && !slices.Contains(s.Keys, key) {
		s.Keys = append(s.Keys, key)
	}
}

type parsedSeen struct {
	entry SeenEntry
	ts    time.Time
}

// Prune advances Floor monotonically behind StartTime by window, drops seen
// entries older than Floor, and caps retained entries to maxEntries without
// allowing evicted keys to replay.
func (s *State) Prune(window time.Duration, maxEntries int) {
	s.Normalize()
	if s.StartTime == "" {
		return
	}
	highWater, err := time.Parse(time.RFC3339Nano, s.StartTime)
	if err != nil {
		return
	}
	var floor time.Time
	var hasFloor bool
	if s.Floor != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, s.Floor); err == nil {
			floor, hasFloor = parsed, true
		}
	}
	if window > 0 {
		candidate := highWater.Add(-window)
		if !hasFloor || candidate.After(floor) {
			floor = candidate
		}
	} else if !hasFloor {
		floor = highWater
	}

	byKey := make(map[string]parsedSeen, len(s.Seen))
	for _, entry := range s.Seen {
		ts, err := time.Parse(time.RFC3339Nano, entry.StartTime)
		if err != nil || ts.Before(floor) {
			continue
		}
		if prev, exists := byKey[entry.Key]; !exists || ts.After(prev.ts) {
			byKey[entry.Key] = parsedSeen{entry: entry, ts: ts}
		}
	}
	entries := make([]parsedSeen, 0, len(byKey))
	for _, item := range byKey {
		entries = append(entries, item)
	}
	slices.SortFunc(entries, func(a, b parsedSeen) int {
		if order := a.ts.Compare(b.ts); order != 0 {
			return order
		}
		return cmp.Compare(a.entry.Key, b.entry.Key)
	})

	if maxEntries > 0 && len(entries) > maxEntries {
		cut := len(entries) - maxEntries
		droppedTS := entries[cut-1].ts
		for cut < len(entries) && !entries[cut].ts.After(droppedTS) {
			cut++
		}
		if cut < len(entries) {
			if entries[cut].ts.After(floor) {
				floor = entries[cut].ts
			}
			entries = entries[cut:]
		} else {
			// More than maxEntries rows shared the newest timestamp; advance past
			// that instant so none of the evicted rows can replay.
			next := droppedTS.Add(time.Nanosecond)
			if next.After(floor) {
				floor = next
			}
			entries = nil
		}
	}

	s.Floor = floor.Format(time.RFC3339Nano)
	if len(entries) == 0 {
		s.Seen = nil
	} else {
		s.Seen = make([]SeenEntry, len(entries))
		for i, item := range entries {
			s.Seen[i] = item.entry
		}
	}
	if highWater.Before(floor) {
		s.Keys = nil
	} else {
		slices.Sort(s.Keys)
		s.Keys = slices.Compact(s.Keys)
	}
}
