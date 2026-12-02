package nativeagent

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/lucas-lepajollec/loom/internal/loom/store"
)

// ImportSnapshot captures exactly the blocks exposed by Codeman's response viewer.
// Imported records do not get an executor or an assumed native CLI resume ID.
func ImportSnapshot(root, source, sourceID string, s Session, events []Event) (Session, error) {
	if source == "" || sourceID == "" || len(events) == 0 || profiles[s.Provider] == "" {
		return s, errors.New("source has no supported conversation to copy")
	}
	h := sha256.Sum256([]byte("codeman-v1\x00" + source + "\x00" + sourceID))
	h[6] = (h[6] & 15) | 80
	h[8] = (h[8] & 63) | 128
	s.ID = fmt.Sprintf("%x-%x-%x-%x-%x", h[:4], h[4:6], h[6:8], h[8:10], h[10:16])
	s.Archive = true
	var journal bytes.Buffer
	encoder := json.NewEncoder(&journal)
	for _, event := range events {
		if err := encoder.Encode(event); err != nil {
			return s, err
		}
	}
	launchLock.Lock()
	defer launchLock.Unlock()
	if err := os.MkdirAll(root, 0700); err != nil {
		return s, err
	}
	dest := filepath.Join(root, s.ID)
	if prior, e := Read(root, s.ID); e == nil {
		if !prior.Archive {
			return s, errors.New("session ID collision")
		}
		path := filepath.Join(dest, "events.jsonl")
		old, e := os.ReadFile(path)
		if e != nil {
			return s, e
		}
		if !bytes.HasPrefix(journal.Bytes(), old) {
			return s, errors.New("source history changed; existing snapshot preserved")
		}
		if journal.Len() != len(old) {
			if e = store.WriteFileAtomic(path, journal.Bytes(), 0600); e != nil {
				return s, e
			}
		}
		return prior, nil
	}
	// Publish both files together. Navigation never sees a partial import.
	tmp, e := os.MkdirTemp(root, ".import-")
	if e != nil {
		return s, e
	}
	defer os.RemoveAll(tmp)
	raw, e := json.Marshal(s)
	if e != nil {
		return s, e
	}
	if e = store.WriteFileAtomic(filepath.Join(tmp, "session.json"), raw, 0600); e != nil {
		return s, e
	}
	if e = store.WriteFileAtomic(filepath.Join(tmp, "events.jsonl"), journal.Bytes(), 0600); e != nil {
		return s, e
	}
	return s, os.Rename(tmp, dest)
}
