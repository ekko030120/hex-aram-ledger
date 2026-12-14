//go:build !windows

package registry

func RegisterHexAramProtocol(exePath string) error {
	return nil
}

func IsHexAramProtocolRegistered() (bool, string) {
	return false, ""
}
