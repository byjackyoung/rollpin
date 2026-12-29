package state

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"

	"github.com/byjackyoung/rollpin/internal/compose"
	"github.com/byjackyoung/rollpin/internal/rollout"
	"github.com/byjackyoung/rollpin/internal/scanner"
)

const maxHistoryEntries = 500

// Snapshot is the on-disk persisted state of rollpin.
type Snapshot struct {
	LastScan  *scanner.Report   `json:"last_scan,omitempty"`
	History   []rollout.Record  `json:"history,omitempty"`
	Notified  map[string]string `json:"notified,omitempty"`  // "<project>/<service>" -> last notified candidate tag
	Dismissed map[string]string `json:"dismissed,omitempty"` // "<project>/<service>" -> dismissed candidate tag
}

// Store provides thread-safe atomic persistence for scan results, rollout
// audit history, notification deduplication, and dismissed update versions.
type Store struct {
	path string
	mu   sync.RWMutex
	data Snapshot
}

// Open loads an existing state file or initializes an empty store.
func Open(path string) (*Store, error) {
	st := &Store{
		path: path,
		data: Snapshot{
			Notified:  make(map[string]string),
			Dismissed: make(map[string]string),
		},
	}
	if path == "" {
		return st, nil
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return st, nil
		}
		return nil, err
	}
	if len(raw) == 0 {
		return st, nil
	}
	if err := json.Unmarshal(raw, &st.data); err != nil {
		return nil, err
	}
	if st.data.Notified == nil {
		st.data.Notified = make(map[string]string)
	}
	if st.data.Dismissed == nil {
		st.data.Dismissed = make(map[string]string)
	}
	return st, nil
}

func (s *Store) persistLocked() error {
	if s.path == "" {
		return nil
	}
	if dir := filepath.Dir(s.path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	encoded, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return err
	}
	return compose.WriteFileAtomic(s.path, append(encoded, '\n'))
}

// SetLastScan saves the latest scan report atomically.
func (s *Store) SetLastScan(rep *scanner.Report) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.LastScan = rep
	return s.persistLocked()
}

// LastScan returns the latest stored scan report.
func (s *Store) LastScan() *scanner.Report {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.data.LastScan
}

// AppendRollout prepends a rollout audit record (newest first).
func (s *Store) AppendRollout(rec rollout.Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.History = append([]rollout.Record{rec}, s.data.History...)
	if len(s.data.History) > maxHistoryEntries {
		s.data.History = s.data.History[:maxHistoryEntries]
	}
	return s.persistLocked()
}

// History returns a copy of rollout audit records (newest first).
func (s *Store) History(limit int) []rollout.Record {
	s.mu.RLock()
	defer s.mu.RUnlock()
	n := len(s.data.History)
	if limit > 0 && limit < n {
		n = limit
	}
	out := make([]rollout.Record, n)
	copy(out, s.data.History[:n])
	return out
}

// LastGoodImage returns the previous image from the most recent succeeded
// rollout for project/service so `rollpin rollback` can revert cleanly.
func (s *Store) LastGoodImage(project, service string) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, rec := range s.data.History {
		if rec.Project == project && rec.Service == service && rec.Outcome == rollout.OutcomeSucceeded && rec.FromImage != "" {
			return rec.FromImage, true
		}
	}
	return "", false
}

// ShouldNotify returns true if this (serviceID, candidateTag) hasn't been notified yet.
func (s *Store) ShouldNotify(serviceID, candidateTag string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return candidateTag != "" && s.data.Notified[serviceID] != candidateTag
}

// MarkNotified records that candidateTag has been announced for serviceID.
func (s *Store) MarkNotified(serviceID, candidateTag string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Notified[serviceID] = candidateTag
	return s.persistLocked()
}

// Dismiss marks (or clears when tag=="") a candidate tag as dismissed in the UI.
func (s *Store) Dismiss(serviceID, tag string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if tag == "" {
		delete(s.data.Dismissed, serviceID)
	} else {
		s.data.Dismissed[serviceID] = tag
	}
	return s.persistLocked()
}

// DismissedMap returns a copy of dismissed versions.
func (s *Store) DismissedMap() map[string]string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]string, len(s.data.Dismissed))
	for k, v := range s.data.Dismissed {
		out[k] = v
	}
	return out
}
