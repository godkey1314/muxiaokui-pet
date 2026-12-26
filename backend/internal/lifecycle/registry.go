package lifecycle

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// RegistrationFileName is the runtime-dir file where a running server advertises itself.
const RegistrationFileName = "server.json"

// Registration is what a running server publishes so frontends can attach instead of spawning another.
type Registration struct {
	URL          string `json:"url"`
	PID          int    `json:"pid"`
	EnableStudio bool   `json:"enableStudio"`
}

// WriteRegistration atomically publishes the registration (temp file + rename).
func WriteRegistration(path string, reg Registration) error {
	payload, err := json.Marshal(reg)
	if err != nil {
		return fmt.Errorf("marshal server registration: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create registration dir: %w", err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, payload, 0o644); err != nil {
		return fmt.Errorf("write server registration: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("publish server registration: %w", err)
	}
	return nil
}

// ReadRegistration returns os.ErrNotExist when no server has registered.
func ReadRegistration(path string) (Registration, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Registration{}, err
	}
	var reg Registration
	if err := json.Unmarshal(raw, &reg); err != nil {
		return Registration{}, fmt.Errorf("parse server registration: %w", err)
	}
	if reg.URL == "" || reg.PID <= 0 {
		return Registration{}, errors.New("incomplete server registration")
	}
	return reg, nil
}

// RemoveRegistration deletes the file only if it still belongs to pid, so a retiring server never
// erases the registration of the server that replaced it.
func RemoveRegistration(path string, pid int) {
	reg, err := ReadRegistration(path)
	if err != nil || reg.PID != pid {
		return
	}
	_ = os.Remove(path)
}
