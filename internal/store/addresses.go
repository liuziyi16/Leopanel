package store

import (
	"encoding/json"
	"strings"
)

// MaxOtherURLs caps the user-managed "其他地址" list per card/service.
const MaxOtherURLs = 8

// CleanOtherURLs trims, drops empties and exact duplicates, caps length.
func CleanOtherURLs(list []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, u := range list {
		u = strings.TrimSpace(u)
		if u == "" || seen[u] {
			continue
		}
		seen[u] = true
		out = append(out, u)
		if len(out) >= MaxOtherURLs {
			break
		}
	}
	return out
}

// MergeOtherURLs: explicit list wins; empty list derives from legacy
// wan/custom fields (old rows, old backups, old MCP callers).
func MergeOtherURLs(list []string, legacy ...string) []string {
	if cleaned := CleanOtherURLs(list); len(cleaned) > 0 {
		return cleaned
	}
	return CleanOtherURLs(legacy)
}

// LegacyPair returns first two others for wan/custom back-compat sync,
// so downgrading keeps the first two addresses working.
func LegacyPair(list []string) (string, string) {
	list = CleanOtherURLs(list)
	wan, custom := "", ""
	if len(list) > 0 {
		wan = list[0]
	}
	if len(list) > 1 {
		custom = list[1]
	}
	return wan, custom
}

func MarshalOtherURLs(list []string) string {
	b, err := json.Marshal(CleanOtherURLs(list))
	if err != nil {
		return "[]"
	}
	return string(b)
}

// ParseOtherURLs reads the JSON column; empty/corrupt falls back to
// legacy fields so pre-migration rows surface their wan/custom.
func ParseOtherURLs(raw string, legacy ...string) []string {
	var list []string
	if strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &list)
	}
	return MergeOtherURLs(list, legacy...)
}

// NormalizeAddresses syncs Card.OtherURLs with legacy Wan/Custom.
// Explicit non-empty list is authoritative; empty list + legacy set
// (old callers) derives the list. Clearing all sends empty everywhere.
func (c *Card) NormalizeAddresses() {
	c.OtherURLs = MergeOtherURLs(c.OtherURLs, c.WanURL, c.CustomURL)
	c.WanURL, c.CustomURL = LegacyPair(c.OtherURLs)
}

func (in *Integration) NormalizeAddresses() {
	in.OpenOtherURLs = MergeOtherURLs(in.OpenOtherURLs, in.OpenURLWan, in.OpenURLCustom)
	in.OpenURLWan, in.OpenURLCustom = LegacyPair(in.OpenOtherURLs)
}
