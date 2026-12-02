package nativeagent

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/lucas-lepajollec/loom/internal/loom/store"
)

// A crash after writing to the pipe but before its acknowledgement is ambiguous.
// Record intent first and require inspection in that case, never automatic redelivery.
type receipt struct {
	Hash     string `json:"hash"`
	Accepted bool   `json:"accepted"`
}

func deliverOnce(dir string, a Action, send func() error) error {
	b, e := json.Marshal(a)
	if e != nil {
		return e
	}
	hash := fmt.Sprintf("%x", sha256.Sum256(b))
	path := filepath.Join(dir, a.ID)
	if raw, e := os.ReadFile(path); e == nil {
		var r receipt
		if e = json.Unmarshal(raw, &r); e != nil {
			return e
		}
		if r.Hash != hash {
			return errors.New("action ID already used")
		}
		if !r.Accepted {
			return errors.New("delivery uncertain after interruption; inspect session history")
		}
		return nil
	} else if !os.IsNotExist(e) {
		return e
	}
	write := func(accepted bool) error {
		b, _ := json.Marshal(receipt{hash, accepted})
		return store.WriteFileAtomic(path, b, 0600)
	}
	if e = write(false); e != nil {
		return e
	}
	if e = send(); e != nil {
		// Validation happens before any CLI write. Transport errors may be ambiguous.
		var uncertain *deliveryError
		if !errors.As(e, &uncertain) {
			if removeErr := os.Remove(path); removeErr != nil {
				return removeErr
			}
		}
		return e
	}
	return write(true)
}

type deliveryError struct{ error }
