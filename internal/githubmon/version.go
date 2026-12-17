package githubmon

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/liuziyi16/leopanel/internal/store"
)

// Current-version resolution for monitored repos: a repo may be bound
// to a Docker container, and the version actually running is derived
// from (in priority order) a manual override, the image tag, the OCI
// version label, or finally the OCI revision label (display only —
// a commit hash cannot be compared against release tags).

// Version sources reported to the UI.
const (
	SourceManual   = "manual"
	SourceImageTag = "image-tag"
	SourceLabel    = "image-label"
	SourceRevision = "revision"
)

var (
	// dotted numeric version with optional v prefix and suffix
	// (arch/os/build): 3.2.17, v0.1.6638, 4.10.2.0-amd64, 2026.12.2
	versionLikeRe = regexp.MustCompile(`^[vV]?(\d+(?:\.\d+)+)(?:[-+._][0-9A-Za-z.-]+)?$`)
	// single-component versions only count with an explicit v prefix
	// (a bare numeric image tag is more likely a variant than a version)
	versionSingleRe = regexp.MustCompile(`^[vV](\d+)(?:[-+._][0-9A-Za-z.-]+)?$`)
)

// ParseVersion normalizes a version string to numeric segments:
// "v0.1.6638" -> [0 1 6638], "4.10.2.0-amd64" -> [4 10 2 0],
// "2026.12.2" -> [2026 12 2]. ok=false for non-versions ("latest",
// commit hashes, "canary", ...).
func ParseVersion(s string) ([]int, bool) {
	s = strings.TrimSpace(s)
	m := versionLikeRe.FindStringSubmatch(s)
	if m == nil {
		m = versionSingleRe.FindStringSubmatch(s)
	}
	if m == nil {
		return nil, false
	}
	parts := strings.Split(m[1], ".")
	out := make([]int, len(parts))
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return nil, false
		}
		out[i] = n
	}
	return out, true
}

// CompareVersions compares two version strings numerically segment by
// segment (missing segments count as 0, so 2.0 == 2.0.0). ok=false
// when either side is not a parseable version.
func CompareVersions(a, b string) (int, bool) {
	av, aok := ParseVersion(a)
	bv, bok := ParseVersion(b)
	if !aok || !bok {
		return 0, false
	}
	for i := 0; i < len(av) || i < len(bv); i++ {
		var x, y int
		if i < len(av) {
			x = av[i]
		}
		if i < len(bv) {
			y = bv[i]
		}
		if x != y {
			if x < y {
				return -1, true
			}
			return 1, true
		}
	}
	return 0, true
}

// ImageTag extracts the tag from an image reference
// ("ghcr.io/x/y:1.2.3" -> "1.2.3", "localhost:5000/x" -> "",
// "x@sha256:abc" -> "").
func ImageTag(imageRef string) string {
	ref := strings.TrimSpace(imageRef)
	if i := strings.Index(ref, "@"); i >= 0 {
		ref = ref[:i]
	}
	slash := strings.LastIndex(ref, "/")
	colon := strings.LastIndex(ref, ":")
	if colon <= slash {
		return ""
	}
	return ref[colon+1:]
}

// ResolveCurrentVersion picks the running version for a bound repo.
// override is the user's manual currentVersion; imageRef/labels come
// from the bound container's image. Returns ("", "") when nothing
// usable is known.
func ResolveCurrentVersion(override, imageRef string, labels map[string]string) (version, source string) {
	if v := strings.TrimSpace(override); v != "" {
		return v, SourceManual
	}
	if tag := ImageTag(imageRef); tag != "" {
		if _, ok := ParseVersion(tag); ok {
			return tag, SourceImageTag
		}
	}
	if v := strings.TrimSpace(labels["org.opencontainers.image.version"]); v != "" {
		if _, ok := ParseVersion(v); ok {
			return v, SourceLabel
		}
	}
	if rev := strings.TrimSpace(labels["org.opencontainers.image.revision"]); rev != "" {
		if len(rev) > 7 {
			rev = rev[:7]
		}
		return rev, SourceRevision
	}
	return "", ""
}

// isFormalRelease: stable releases only — prereleases and canary /
// nightly builds never count toward lag.
func isFormalRelease(r store.Release) bool {
	if r.Prerelease {
		return false
	}
	hay := strings.ToLower(r.Tag + " " + r.Name)
	for _, marker := range []string{"canary", "nightly"} {
		if strings.Contains(hay, marker) {
			return false
		}
	}
	return true
}

// Lag counts formal releases newer than current. known=false when
// current is not a parseable version or no formal release data is
// retained yet. capped=true when every retained formal release is
// newer than current, so the true lag may exceed the retained window.
func Lag(releases []store.Release, current string) (count int, known, capped bool) {
	if _, ok := ParseVersion(current); !ok {
		return 0, false, false
	}
	formal := 0
	for _, r := range releases {
		if !isFormalRelease(r) {
			continue
		}
		cmp, ok := CompareVersions(r.Tag, current)
		if !ok {
			continue
		}
		formal++
		if cmp > 0 {
			count++
		}
	}
	if formal == 0 {
		return 0, false, false
	}
	// Only claim "capped" when the retained window is full; with a
	// short history every release being newer is exact, not a floor.
	return count, true, count == formal && formal >= ReleaseRetention
}
