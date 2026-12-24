package updater

import (
	"errors"
	"os"
)

var ErrNoBackup = errors.New("no previous version backup available")

func backupPath(target string) string {
	return target + ".prev"
}

func HasBackup(target string) bool {
	if target == "" {
		return false
	}
	_, err := os.Stat(backupPath(target))
	return err == nil
}

// ReplaceBinary atomically moves the current binary to .prev and puts newBinary in place.
func ReplaceBinary(target, newBinary string) error {
	prev := backupPath(target)
	_ = os.Remove(prev)
	if err := os.Rename(target, prev); err != nil {
		return err
	}
	if err := os.Rename(newBinary, target); err != nil {
		_ = os.Rename(prev, target)
		return err
	}
	return nil
}

// RollbackBinary restores the .prev backup over the current binary.
func RollbackBinary(target string) error {
	prev := backupPath(target)
	if !HasBackup(target) {
		return ErrNoBackup
	}
	currentTmp := target + ".rolled"
	_ = os.Remove(currentTmp)
	if err := os.Rename(target, currentTmp); err != nil {
		return err
	}
	if err := os.Rename(prev, target); err != nil {
		_ = os.Rename(currentTmp, target)
		return err
	}
	_ = os.Rename(currentTmp, prev)
	return nil
}

// ReplaceDir atomically swaps a directory with newDir while keeping a .prev backup.
func ReplaceDir(target, newDir string) error {
	prev := backupPath(target)
	_ = os.RemoveAll(prev)
	if _, err := os.Stat(target); err == nil {
		if err := os.Rename(target, prev); err != nil {
			return err
		}
	}
	if err := os.Rename(newDir, target); err != nil {
		_ = os.Rename(prev, target)
		return err
	}
	return nil
}

// RollbackDir restores the .prev directory backup when present.
func RollbackDir(target string) error {
	prev := backupPath(target)
	if target == "" || !HasBackup(target) {
		return nil
	}
	currentTmp := target + ".rolled"
	_ = os.RemoveAll(currentTmp)
	if _, err := os.Stat(target); err == nil {
		if err := os.Rename(target, currentTmp); err != nil {
			return err
		}
	}
	if err := os.Rename(prev, target); err != nil {
		_ = os.Rename(currentTmp, target)
		return err
	}
	_ = os.Rename(currentTmp, prev)
	return nil
}
