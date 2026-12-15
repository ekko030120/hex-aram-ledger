package damage

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// atomicRenameMu serializes in-process MoveFileExW replacements so two goroutines updating the
// same file never collide with Windows NTFS ERROR_ACCESS_DENIED during concurrent rename.
var atomicRenameMu sync.Mutex

// AtomicWriteFile writes data to a uniquely named temporary file in the same directory, flushes to disk,
// and atomically renames it over path so crashes or power loss never leave a truncated JSON file.
func AtomicWriteFile(path string, data []byte, perm os.FileMode) error {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if perm != 0 && perm != 0o600 {
		_ = os.Chmod(tmp, perm)
	}
	atomicRenameMu.Lock()
	var renameErr error
	for attempt := 0; attempt < 5; attempt++ {
		renameErr = os.Rename(tmp, path)
		if renameErr == nil {
			atomicRenameMu.Unlock()
			return nil
		}
		// Transient Windows Defender / Search Indexer read handles clear within milliseconds.
		time.Sleep(time.Duration(15*(attempt+1)) * time.Millisecond)
	}
	atomicRenameMu.Unlock()
	_ = os.Remove(tmp)
	return renameErr
}

type sharedRemarksFile struct {
	Version int               `json:"version"`
	Aliases map[string]string `json:"aliases"`
}

// IsSharedAliasKey reports whether an aliasMemory key identifies a real League account
// (and therefore belongs in the machine-local shared remarks.json rather than a single account's
// manual slot table).
func IsSharedAliasKey(key string) bool {
	if strings.HasPrefix(key, "puuid:") || strings.HasPrefix(key, "sid:") || strings.HasPrefix(key, "gtag:") {
		return true
	}
	if strings.HasPrefix(key, "id:") {
		id := strings.TrimPrefix(key, "id:")
		if id == "" || strings.HasPrefix(id, "slot_") || strings.HasPrefix(id, "custom_") || strings.HasPrefix(id, "lcu_") {
			return false
		}
		return true
	}
	return false
}

// ReadSharedRemarksFile loads machine-local shared friend remarks from remarksPath.
// Missing files return an empty map with exists=false and nil error.
func ReadSharedRemarksFile(remarksPath string) (aliases map[string]string, exists bool, err error) {
	aliases = make(map[string]string)
	if strings.TrimSpace(remarksPath) == "" {
		return aliases, false, nil
	}
	raw, err := os.ReadFile(remarksPath)
	if os.IsNotExist(err) {
		return aliases, false, nil
	}
	if err != nil {
		return aliases, false, err
	}
	var rf sharedRemarksFile
	if err := json.Unmarshal(raw, &rf); err != nil {
		return aliases, true, err
	}
	for k, v := range rf.Aliases {
		if trimmed := strings.TrimSpace(v); trimmed != "" && IsSharedAliasKey(k) {
			aliases[k] = trimmed
		}
	}
	return aliases, true, nil
}

// WriteSharedRemarksFile atomically persists machine-local shared friend remarks to remarksPath.
func WriteSharedRemarksFile(remarksPath string, aliases map[string]string) error {
	if strings.TrimSpace(remarksPath) == "" {
		return nil
	}
	clean := make(map[string]string, len(aliases))
	for k, v := range aliases {
		if trimmed := strings.TrimSpace(v); trimmed != "" && IsSharedAliasKey(k) {
			clean[k] = trimmed
		}
	}
	raw, err := json.MarshalIndent(sharedRemarksFile{
		Version: 1,
		Aliases: clean,
	}, "", "  ")
	if err != nil {
		return err
	}
	return AtomicWriteFile(remarksPath, raw, 0o600)
}

// SeedSharedRemarksFile merges legacy aliasMemory entries into remarksPath without overwriting
// any remark that already exists in remarksPath.
func SeedSharedRemarksFile(remarksPath string, legacyAliases map[string]string) error {
	if strings.TrimSpace(remarksPath) == "" {
		return nil
	}
	existing, exists, err := ReadSharedRemarksFile(remarksPath)
	if err != nil {
		return err
	}
	changed := false
	for k, v := range legacyAliases {
		trimmed := strings.TrimSpace(v)
		if trimmed == "" || !IsSharedAliasKey(k) {
			continue
		}
		if _, already := existing[k]; !already {
			existing[k] = trimmed
			changed = true
		}
	}
	if !changed && exists {
		return nil
	}
	if !changed && len(existing) == 0 {
		return nil
	}
	return WriteSharedRemarksFile(remarksPath, existing)
}
