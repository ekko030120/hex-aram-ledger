package updater

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const appliedMarkerFilename = "update_applied.json"

// AppliedMarker records a freshly completed self-update so the new instance can
// clean up the old executable backup and display a "Updated to vX.Y.Z" confirmation.
type AppliedMarker struct {
	FromVersion   string   `json:"fromVersion"`
	ToVersion     string   `json:"toVersion"`
	AppliedAt     string   `json:"appliedAt"`
	OldBinaryPath string   `json:"oldBinaryPath,omitempty"`
	Notes         []string `json:"notes,omitempty"`
}

// ResolveExecutablePath returns the absolute path of the current binary (resolving symlinks if possible).
func ResolveExecutablePath() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil && resolved != "" {
		return resolved
	}
	return exe
}

// CheckDirWritable verifies whether the directory containing exePath permits creating and renaming files.
func CheckDirWritable(exePath string) (bool, string) {
	if strings.TrimSpace(exePath) == "" {
		return false, "无法定位当前程序路径，请通过浏览器手动下载最新版。"
	}
	dir := filepath.Dir(exePath)
	base := filepath.Base(exePath)
	probe := filepath.Join(dir, fmt.Sprintf(".%s.probe.%d.tmp", base, os.Getpid()))
	f, err := os.OpenFile(probe, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			return false, "当前程序所在目录无写入权限（例如 Program Files），请点「管理员身份重启」或把程序移到桌面/普通文件夹后再自动更新。"
		}
		return false, fmt.Sprintf("程序所在目录不可写（%v），可移到普通文件夹或手动下载更新。", err)
	}
	_ = f.Close()
	_ = os.Remove(probe)
	return true, ""
}

// StagingPath returns a temporary staging file path in the same directory as exePath
// (same volume guarantees atomic os.Rename without cross-device copy errors).
func StagingPath(exePath string) string {
	dir := filepath.Dir(exePath)
	base := filepath.Base(exePath)
	return filepath.Join(dir, fmt.Sprintf(".%s.update.%d.tmp", base, os.Getpid()))
}

func renameWithRetry(src, dst string, attempts int) error {
	var lastErr error
	for i := 0; i < attempts; i++ {
		if err := os.Rename(src, dst); err == nil {
			return nil
		} else {
			lastErr = err
		}
		if i < attempts-1 {
			wait := time.Duration(50*(i+1)) * time.Millisecond
			if wait > 250*time.Millisecond {
				wait = 250 * time.Millisecond
			}
			time.Sleep(wait)
		}
	}
	return lastErr
}

// SwapExecutable atomically replaces exePath with stagingPath on Windows/POSIX,
// keeping the running executable moved to backupPath and rolling back automatically on error.
func SwapExecutable(exePath, stagingPath string) (string, error) {
	if strings.TrimSpace(exePath) == "" || strings.TrimSpace(stagingPath) == "" {
		return "", errors.New("无效的程序替换路径")
	}
	if _, err := os.Stat(stagingPath); err != nil {
		return "", fmt.Errorf("未找到校验完成的更新包: %w", err)
	}

	backupPath := exePath + ".old"
	if _, err := os.Stat(backupPath); err == nil {
		if rmErr := os.Remove(backupPath); rmErr != nil {
			// Prior .old is still locked; pick a fresh unique backup name so swap still succeeds.
			backupPath = fmt.Sprintf("%s.old.%d", exePath, time.Now().UnixNano())
		}
	}

	if err := renameWithRetry(exePath, backupPath, 12); err != nil {
		// Retry once with a unique backup name in case backupPath collided transiently.
		altBackup := fmt.Sprintf("%s.old.%d", exePath, time.Now().UnixNano())
		if err2 := renameWithRetry(exePath, altBackup, 6); err2 != nil {
			return "", fmt.Errorf("无法备份当前运行程序（可能被安全软件锁定）: %w", err)
		}
		backupPath = altBackup
	}

	if err := renameWithRetry(stagingPath, exePath, 15); err != nil {
		// Critical rollback: restore original executable immediately so the user is never left without the .exe.
		_ = renameWithRetry(backupPath, exePath, 12)
		return "", fmt.Errorf("写入新版本失败，已自动回滚到原版本: %w", err)
	}

	return backupPath, nil
}

// RollbackExecutable restores backupPath back to exePath if launching the new binary fails.
func RollbackExecutable(exePath, backupPath string) error {
	if strings.TrimSpace(exePath) == "" || strings.TrimSpace(backupPath) == "" {
		return nil
	}
	failedPath := fmt.Sprintf("%s.failed.%d.tmp", exePath, time.Now().UnixNano())
	_ = renameWithRetry(exePath, failedPath, 4)
	err := renameWithRetry(backupPath, exePath, 6)
	_ = os.Remove(failedPath)
	return err
}

// LaunchNewInstance starts the newly replaced binary directly via OS process creation (zero shell/cmd quoting bugs).
// Retries briefly if Windows Defender / AV is finishing a real-time scan of the newly swapped binary.
func LaunchNewInstance(exePath string, args []string) error {
	backoffs := []time.Duration{0, 200 * time.Millisecond, 400 * time.Millisecond, 600 * time.Millisecond}
	var lastErr error
	for _, wait := range backoffs {
		if wait > 0 {
			time.Sleep(wait)
		}
		cmd := exec.Command(exePath, args...)
		cmd.Dir = filepath.Dir(exePath)
		if err := cmd.Start(); err == nil {
			if cmd.Process != nil {
				_ = cmd.Process.Release()
			}
			return nil
		} else {
			lastErr = err
		}
	}
	return lastErr
}

func appliedMarkerPath(dataDir string) string {
	if strings.TrimSpace(dataDir) == "" {
		return ""
	}
	return filepath.Join(dataDir, appliedMarkerFilename)
}

// SaveAppliedMarker persists metadata about the just-applied update in dataDir.
func SaveAppliedMarker(dataDir string, m AppliedMarker) error {
	p := appliedMarkerPath(dataDir)
	if p == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p, raw, 0o600)
}

// LoadAppliedMarker reads update_applied.json if present.
func LoadAppliedMarker(dataDir string) *AppliedMarker {
	p := appliedMarkerPath(dataDir)
	if p == "" {
		return nil
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	var m AppliedMarker
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil
	}
	return &m
}

// ClearAppliedMarker deletes update_applied.json.
func ClearAppliedMarker(dataDir string) {
	p := appliedMarkerPath(dataDir)
	if p != "" {
		_ = os.Remove(p)
	}
}

func isOwnedUpdateLeftover(entryName, exeBase string) bool {
	name := entryName
	base := exeBase
	if runtime.GOOS == "windows" {
		name = strings.ToLower(name)
		base = strings.ToLower(base)
	}
	if name == base+".old" {
		return true
	}
	if strings.HasPrefix(name, base+".old.") {
		suffix := name[len(base+".old."):]
		if suffix != "" {
			allDigits := true
			for _, ch := range suffix {
				if ch < '0' || ch > '9' {
					allDigits = false
					break
				}
			}
			if allDigits {
				return true
			}
		}
	}
	if strings.HasPrefix(name, "."+base+".update.") && strings.HasSuffix(name, ".tmp") {
		return true
	}
	if strings.HasPrefix(name, "."+base+".probe.") && strings.HasSuffix(name, ".tmp") {
		return true
	}
	if strings.HasPrefix(name, base+".failed.") && strings.HasSuffix(name, ".tmp") {
		return true
	}
	return false
}

// CleanupOldBinaries removes ONLY backup/staging leftovers created by this executable's own self-updater.
// Returns the number of files that are still locked and could not yet be deleted.
func CleanupOldBinaries(exePath, dataDir string) int {
	if strings.TrimSpace(exePath) == "" {
		return 0
	}
	dir := filepath.Dir(exePath)
	base := filepath.Base(exePath)
	remaining := 0

	if marker := LoadAppliedMarker(dataDir); marker != nil && marker.OldBinaryPath != "" {
		oldDir := filepath.Dir(marker.OldBinaryPath)
		oldBase := filepath.Base(marker.OldBinaryPath)
		sameDir := oldDir == dir
		if runtime.GOOS == "windows" {
			sameDir = strings.EqualFold(oldDir, dir)
		}
		if sameDir && isOwnedUpdateLeftover(oldBase, base) {
			if err := os.Remove(marker.OldBinaryPath); err != nil && !errors.Is(err, os.ErrNotExist) {
				remaining++
			}
		}
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return remaining
	}
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		if !isOwnedUpdateLeftover(ent.Name(), base) {
			continue
		}
		full := filepath.Join(dir, ent.Name())
		if err := os.Remove(full); err != nil && !errors.Is(err, os.ErrNotExist) {
			remaining++
		}
	}
	return remaining
}

// CleanupOldBinariesAsync retries removing locked .old backups over several seconds after a restart.
func CleanupOldBinariesAsync(exePath, dataDir string) {
	go func() {
		backoffs := []time.Duration{
			0,
			300 * time.Millisecond,
			800 * time.Millisecond,
			1500 * time.Millisecond,
			3 * time.Second,
			6 * time.Second,
		}
		for _, wait := range backoffs {
			if wait > 0 {
				time.Sleep(wait)
			}
			if CleanupOldBinaries(exePath, dataDir) == 0 {
				return
			}
		}
	}()
}
