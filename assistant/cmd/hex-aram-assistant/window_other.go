//go:build !windows

package main

func queryPrimaryWorkAreaAndDPI() (workW, workH, dpi int) {
	return 1920, 1040, 96
}

func discoverChromiumCandidates() []string {
	return nil
}
