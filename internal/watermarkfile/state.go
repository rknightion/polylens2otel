package watermarkfile

import "time"

// State holds the latest checkpoint time and the keys at that time.
type State struct {
	StartTime string   `json:"start_time"`
	Keys      []string `json:"keys"`
}

// DedupeKey combines a device ID and the original timestamp text.
func DedupeKey(deviceID, startTime string) string { return deviceID + "\x00" + startTime }

// IsNew reports whether the row is unseen and no older than the loaded checkpoint.
// Call it on the state from before the collection pass, not the state being advanced.
func (s State) IsNew(key string, start time.Time, seen map[string]struct{}) bool {
	if _, duplicate := seen[key]; duplicate {
		return false
	}
	if s.StartTime == "" {
		return true
	}
	checkpoint, err := time.Parse(time.RFC3339Nano, s.StartTime)
	return err != nil || !start.Before(checkpoint)
}

// Advance updates the checkpoint with an emitted row, retaining all keys at the latest time.
func (s *State) Advance(key string, start time.Time) {
	if s.StartTime == "" {
		s.StartTime, s.Keys = start.Format(time.RFC3339Nano), []string{key}
		return
	}
	checkpoint, err := time.Parse(time.RFC3339Nano, s.StartTime)
	if err != nil || start.After(checkpoint) {
		s.StartTime, s.Keys = start.Format(time.RFC3339Nano), []string{key}
		return
	}
	if start.Equal(checkpoint) {
		s.Keys = append(s.Keys, key)
	}
}
