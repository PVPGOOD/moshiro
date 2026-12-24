package updater

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

const (
	defaultMaxAttempts   = 3
	defaultHealthyWindow = 30 * time.Second
)

type pendingMarker struct {
	TargetVersion string `json:"target_version"`
	Attempts      int    `json:"attempts"`
	UpdatedAt     string `json:"updated_at"`
}

func markerPath(binaryPath string) string {
	return filepath.Join(filepath.Dir(binaryPath), ".update-pending.json")
}

// MarkPendingUpdate records that a new binary was just swapped in so the next
// boot can detect crash loops and automatically roll back to .prev.
func MarkPendingUpdate(binaryPath, targetVersion string) error {
	raw, err := json.Marshal(pendingMarker{
		TargetVersion: targetVersion,
		Attempts:      0,
		UpdatedAt:     time.Now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		return err
	}
	return os.WriteFile(markerPath(binaryPath), raw, 0o600)
}

func ClearPendingUpdate(binaryPath string) {
	_ = os.Remove(markerPath(binaryPath))
}

// CheckBootGuard increments the startup attempt counter when a pending update
// marker is present. If attempts exceed maxAttempts and a .prev backup exists,
// it rolls back both binaryPath and webDir and returns rolledBack=true.
func CheckBootGuard(binaryPath, webDir string, maxAttempts int) (rolledBack bool, targetVersion string, err error) {
	if maxAttempts <= 0 {
		maxAttempts = defaultMaxAttempts
	}
	path := markerPath(binaryPath)
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return false, "", nil
	}
	if err != nil {
		return false, "", err
	}
	var m pendingMarker
	if err := json.Unmarshal(raw, &m); err != nil {
		ClearPendingUpdate(binaryPath)
		return false, "", nil
	}
	m.Attempts++
	if m.Attempts > maxAttempts && HasBackup(binaryPath) {
		if err := RollbackBinary(binaryPath); err != nil {
			return false, m.TargetVersion, err
		}
		_ = RollbackDir(webDir)
		ClearPendingUpdate(binaryPath)
		return true, m.TargetVersion, nil
	}
	updated, _ := json.Marshal(m)
	_ = os.WriteFile(path, updated, 0o600)
	return false, m.TargetVersion, nil
}

// StartHealthyTimer clears the pending update marker once the process stays up
// cleanly past healthyWindow.
func StartHealthyTimer(binaryPath string, healthyWindow time.Duration) {
	if healthyWindow <= 0 {
		healthyWindow = defaultHealthyWindow
	}
	if _, err := os.Stat(markerPath(binaryPath)); err != nil {
		return
	}
	go func() {
		time.Sleep(healthyWindow)
		ClearPendingUpdate(binaryPath)
	}()
}
