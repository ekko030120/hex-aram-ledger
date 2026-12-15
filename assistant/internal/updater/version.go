package updater

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var semverRe = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]+))?(?:\+[0-9A-Za-z.-]+)?$`)

type parsedVersion struct {
	major int
	minor int
	patch int
	pre   string
}

func parseVersion(raw string) (parsedVersion, bool) {
	m := semverRe.FindStringSubmatch(strings.TrimSpace(raw))
	if len(m) < 4 {
		return parsedVersion{}, false
	}
	maj, err1 := strconv.Atoi(m[1])
	min, err2 := strconv.Atoi(m[2])
	pat, err3 := strconv.Atoi(m[3])
	if err1 != nil || err2 != nil || err3 != nil {
		return parsedVersion{}, false
	}
	return parsedVersion{
		major: maj,
		minor: min,
		patch: pat,
		pre:   m[4],
	}, true
}

// NormalizeVersion strips any leading "v" and build metadata, returning "" if invalid.
func NormalizeVersion(raw string) string {
	v, ok := parseVersion(raw)
	if !ok {
		return ""
	}
	if v.pre != "" {
		return fmt.Sprintf("%d.%d.%d-%s", v.major, v.minor, v.patch, v.pre)
	}
	return fmt.Sprintf("%d.%d.%d", v.major, v.minor, v.patch)
}

// CompareVersions compares two semver strings, returning -1, 0, or 1.
// Invalid versions sort lower than valid versions.
func CompareVersions(a, b string) int {
	va, okA := parseVersion(a)
	vb, okB := parseVersion(b)
	if !okA && !okB {
		return 0
	}
	if !okA {
		return -1
	}
	if !okB {
		return 1
	}
	if va.major != vb.major {
		if va.major > vb.major {
			return 1
		}
		return -1
	}
	if va.minor != vb.minor {
		if va.minor > vb.minor {
			return 1
		}
		return -1
	}
	if va.patch != vb.patch {
		if va.patch > vb.patch {
			return 1
		}
		return -1
	}
	if va.pre == vb.pre {
		return 0
	}
	if va.pre == "" {
		return 1 // stable > prerelease
	}
	if vb.pre == "" {
		return -1
	}
	partsA := strings.Split(va.pre, ".")
	partsB := strings.Split(vb.pre, ".")
	n := len(partsA)
	if len(partsB) > n {
		n = len(partsB)
	}
	for i := 0; i < n; i++ {
		if i >= len(partsA) {
			return -1
		}
		if i >= len(partsB) {
			return 1
		}
		pa, pb := partsA[i], partsB[i]
		na, errA := strconv.Atoi(pa)
		nb, errB := strconv.Atoi(pb)
		switch {
		case errA == nil && errB == nil:
			if na != nb {
				if na > nb {
					return 1
				}
				return -1
			}
		case errA == nil && errB != nil:
			return -1
		case errA != nil && errB == nil:
			return 1
		default:
			if pa != pb {
				if pa > pb {
					return 1
				}
				return -1
			}
		}
	}
	return 0
}

// IsNewerVersion returns true strictly when latest is a valid semver greater than current.
func IsNewerVersion(latest, current string) bool {
	if NormalizeVersion(latest) == "" {
		return false
	}
	if NormalizeVersion(current) == "" {
		return true
	}
	return CompareVersions(latest, current) > 0
}
