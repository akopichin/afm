package accounting

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const usageFileName = "usage.jsonl"

// ErrCorruptUsage: a complete line in usage.jsonl did not parse.
var ErrCorruptUsage = errors.New("accounting: corrupt usage.jsonl")

// Store is the single live writer of a run's usage.jsonl.
type Store struct {
	mu          sync.Mutex
	f           *os.File
	r           *Resolver
	ledger      Ledger
	unavailable bool
	lastErr     error

	// counts changes that affect CostSnapshot: an Append or latching unavailable
	revision       uint64
	cachedRevision uint64
	cachedBundle   *CostBundle
}

// Open replays usage.jsonl, so a resumed run keeps earlier usage.
func Open(runDir string, r *Resolver) (*Store, error) {
	path := filepath.Join(runDir, usageFileName)

	ledger, loadErr := loadLedger(path)
	if loadErr != nil && !errors.Is(loadErr, ErrCorruptUsage) {
		return nil, loadErr
	}

	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return nil, err
	}

	s := &Store{f: f, r: r}
	if ledger != nil {
		s.ledger = *ledger
	}
	if loadErr != nil {
		// Corrupt: do not block resume, but stop extending the file.
		s.unavailable = true
		s.lastErr = loadErr
		return s, loadErr
	}
	return s, nil
}

// Load reads a run's usage.jsonl read-only; a bad interior line is ErrCorruptUsage.
func Load(runDir string) (*Ledger, error) {
	l, err := loadLedger(filepath.Join(runDir, usageFileName))
	if err != nil {
		return nil, err
	}
	return l, nil
}

func loadLedger(path string) (*Ledger, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &Ledger{}, nil
		}
		return nil, err
	}

	l := &Ledger{}
	endsWithNewline := len(data) > 0 && data[len(data)-1] == '\n'
	lines := bytes.Split(data, []byte("\n"))
	for i, line := range lines {
		isLast := i == len(lines)-1
		if isLast {
			if !endsWithNewline {
				// Torn tail without "\n" was never committed: not corruption.
				break
			}
			if len(line) == 0 {
				continue
			}
		}
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var rec UsageRecord
		if jsonErr := json.Unmarshal(line, &rec); jsonErr != nil {
			return nil, ErrCorruptUsage
		}
		l.Add(rec)
	}
	return l, nil
}

// Append fsyncs before updating the ledger. A write failure disables accounting, it must not fail the stage.
func (s *Store) Append(obs Observation, stageID, phase, scope string) error {
	return s.appendRecord(BuildRecord(s.r, obs, stageID, phase, scope))
}

// AppendTask is Append with task attribution, into the same ledger so every call is counted once.
func (s *Store) AppendTask(obs Observation, meta TaskMeta, phase, scope string) error {
	return s.appendRecord(BuildTaskRecord(s.r, obs, meta, phase, scope))
}

// A write failure disables accounting, it must not fail the stage or task.
func (s *Store) appendRecord(rec UsageRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.unavailable {
		return s.lastErr
	}

	now := time.Now().UTC().Format(time.RFC3339)
	if rec.StartedAt == "" {
		rec.StartedAt = now
	}
	if rec.FinishedAt == "" {
		rec.FinishedAt = now
	}

	data, err := json.Marshal(rec)
	if err != nil {
		s.markUnavailable(err)
		return err
	}
	data = append(data, '\n')

	if _, err := s.f.Write(data); err != nil {
		s.markUnavailable(err)
		return err
	}
	if err := s.f.Sync(); err != nil {
		s.markUnavailable(err)
		return err
	}

	s.ledger.Add(rec)
	s.revision++
	return nil
}

// call with mu held
func (s *Store) markUnavailable(err error) {
	s.unavailable = true
	s.lastErr = err
	s.revision++
}

// Snapshot returns a copy of the ledger, safe against further Appends.
func (s *Store) Snapshot() *Ledger {
	s.mu.Lock()
	defer s.mu.Unlock()
	return &Ledger{recs: append([]UsageRecord(nil), s.ledger.recs...)}
}

// Unavailable: a write failure or a corrupt file disabled writes for good.
func (s *Store) Unavailable() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.unavailable
}

// Close closes the file.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.f.Close()
}
