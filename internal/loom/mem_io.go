package loom

import (
	"errors"
	"strings"
)

// errMemLocked is returned when an older encrypted vault record is accessed while locked.
var errMemLocked = errors.New("data encrypted, vault locked")

func memEncActive() bool {
	switch strings.ToLower(strings.TrimSpace(ReadConfig()["MEM_ENCRYPTED"])) {
	case "1", "on", "true", "yes", "oui":
		return true
	}
	return false
}

func decodeMemContent(raw []byte) ([]byte, error) {
	if !looksEncrypted(raw) {
		return raw, nil
	}
	dek, err := currentDEK()
	if err != nil {
		return nil, errMemLocked
	}
	return decPage(dek, raw)
}

func encodeMemContent(plain []byte) ([]byte, error) {
	if !memEncActive() {
		return plain, nil
	}
	dek, err := currentDEK()
	if err != nil {
		return nil, errMemLocked
	}
	return encPage(dek, plain)
}
