//go:build !windows

package cloud

import (
	"net/http"
	"net/url"
)

func readWindowsSystemProxy(req *http.Request) (*url.URL, error) {
	return nil, nil
}
