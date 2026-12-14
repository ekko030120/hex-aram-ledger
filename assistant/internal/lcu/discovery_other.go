//go:build !windows

package lcu

import (
	"errors"
	"os"
)

func readFileSharedPlatform(path string) ([]byte, error) {
	return os.ReadFile(path)
}

func readFileHeadSharedPlatform(path string, maxBytes int) ([]byte, error) {
	return readFileHeadDefault(path, maxBytes)
}

func IsCurrentProcessElevated() bool {
	return false
}

func findAllLeagueProcessesPlatform() []ProcessInfo {
	return nil
}

func findLeagueProcessPlatform() ProcessInfo {
	return ProcessInfo{}
}

func queryLeagueCommandLinePlatform() string {
	return ""
}

func discoverInstallDirsPlatform() []string {
	return nil
}

func RelaunchElevated(extraArgs []string) error {
	return errors.New("elevation relaunch is only supported on Windows")
}
