package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Disk-cache bounds. Every cache directory under the data dir has a
// size/count cap enforced on write (oldest-mtime first), so no cache
// grows without bound:
//
//   - wallpaper/            single current.* file (≤12MB), replaced
//     in place — bounded by construction (media.go).
//   - icons/branding/       single icon-512.png + meta.json.
//   - icons/ (site icons)   ≤64MB / 2000 entries, LRU by meta mtime
//     (touched on cache hits); refetchable, eviction is invisible.
//   - icons/iconify/        ≤32MB / 2000 SVGs, same LRU rule.
//   - icons/uploads/        user uploads (≤1MB each) are gallery
//     data, not a refetchable cache: only uploads no card/group/
//     logo/widget references are evictable, oldest first, beyond
//     256MB / 1000 files. Referenced uploads are never deleted.
//   - notification-images/  200MB LRU via its DB index
//     (notifications_extra.go).
const (
	siteIconCacheCapBytes   = 64 << 20
	siteIconCacheMaxEntries = 2000
	iconifyCacheCapBytes    = 32 << 20
	iconifyCacheMaxEntries  = 2000
	uploadGalleryCapBytes   = 256 << 20
	uploadGalleryMaxFiles   = 1000
)

// pruneCacheDir evicts oldest groups of files in dir until the total
// size of matched files fits capBytes and the group count fits
// maxGroups (0 = no count cap). Files are grouped by groupKey (e.g. a
// site icon's image + meta pair shares one key and is deleted
// together); a group's age is its newest file's mtime. Groups for
// which keep(key) is true are never evicted (they still count toward
// the totals). Unmatched files are ignored entirely. Best-effort:
// errors just leave the cache as-is until the next write.
func pruneCacheDir(dir string, capBytes int64, maxGroups int,
	match func(name string) bool,
	groupKey func(name string) string,
	keep func(key string) bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type group struct {
		key   string
		files []string
		size  int64
		mtime time.Time
	}
	groups := map[string]*group{}
	var total int64
	for _, e := range entries {
		if e.IsDir() || !match(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		key := groupKey(e.Name())
		g := groups[key]
		if g == nil {
			g = &group{key: key}
			groups[key] = g
		}
		g.files = append(g.files, e.Name())
		g.size += info.Size()
		total += info.Size()
		if info.ModTime().After(g.mtime) {
			g.mtime = info.ModTime()
		}
	}
	if total <= capBytes && (maxGroups == 0 || len(groups) <= maxGroups) {
		return
	}
	ordered := make([]*group, 0, len(groups))
	for _, g := range groups {
		ordered = append(ordered, g)
	}
	sort.Slice(ordered, func(i, j int) bool {
		if !ordered[i].mtime.Equal(ordered[j].mtime) {
			return ordered[i].mtime.Before(ordered[j].mtime)
		}
		return ordered[i].key < ordered[j].key
	})
	remaining := len(groups)
	for _, g := range ordered {
		if total <= capBytes && (maxGroups == 0 || remaining <= maxGroups) {
			break
		}
		if keep != nil && keep(g.key) {
			continue
		}
		for _, name := range g.files {
			_ = os.Remove(filepath.Join(dir, name))
		}
		total -= g.size
		remaining--
	}
}

// touchCacheFile refreshes a cache file's mtime at most once a day so
// pruneCacheDir's oldest-first order approximates LRU without a
// filesystem write per hit.
func touchCacheFile(path string, now time.Time) {
	if info, err := os.Stat(path); err == nil &&
		now.Sub(info.ModTime()) > 24*time.Hour {
		_ = os.Chtimes(path, now, now)
	}
}

var siteIconCacheFileRe = regexp.MustCompile(
	`^[0-9a-f]{32}\.(png|jpg|gif|webp|ico|svg|json)$`)

// pruneSiteIconCache bounds icons/ (fetched favicons). The uploads/
// iconify/ branding/ subdirectories are not matched (files only, and
// the name pattern is the 32-hex cache key).
func (s *Server) pruneSiteIconCache() {
	pruneCacheDir(s.iconsDir(), siteIconCacheCapBytes, siteIconCacheMaxEntries,
		siteIconCacheFileRe.MatchString,
		func(name string) string { return name[:32] },
		nil)
}

// pruneIconifyCache bounds icons/iconify/ (fetched Iconify SVGs).
func (s *Server) pruneIconifyCache() {
	pruneCacheDir(s.iconifyDir(), iconifyCacheCapBytes, iconifyCacheMaxEntries,
		func(name string) bool { return strings.HasSuffix(name, ".svg") },
		func(name string) string { return name },
		nil)
}

var uploadedIconRefRe = regexp.MustCompile(
	`[0-9a-f]{64}\.(?:png|jpg|gif|webp|ico|svg)`)

// referencedUploads collects uploaded-icon filenames still referenced
// by a card/group icon, the site logo, or a widget's params. Those
// files are user data (nothing can refetch them) and are exempt from
// gallery pruning. ok=false when any source failed to load: the
// caller must not prune on an incomplete reference set.
func (s *Server) referencedUploads() (refs map[string]bool, ok bool) {
	refs = map[string]bool{}
	scan := func(text string) {
		for _, name := range uploadedIconRefRe.FindAllString(text, -1) {
			refs[name] = true
		}
	}
	cards, err := s.st.ListCards()
	if err != nil {
		return refs, false
	}
	for _, c := range cards {
		scan(c.Icon)
	}
	groups, err := s.st.ListGroups()
	if err != nil {
		return refs, false
	}
	for _, g := range groups {
		scan(g.Icon)
	}
	scan(s.settingOr(setSiteLogo, ""))
	instances, err := s.st.ListWidgetInstances()
	if err != nil {
		return refs, false
	}
	for _, inst := range instances {
		if raw, err := json.Marshal(inst.Params); err == nil {
			scan(string(raw))
		}
	}
	return refs, true
}

// pruneUploadedIcons bounds the upload gallery: beyond the cap the
// oldest unreferenced uploads go first. keepName (the just-uploaded
// file, not yet attached to a card) is always kept.
func (s *Server) pruneUploadedIcons(keepName string) {
	refs, ok := s.referencedUploads()
	if !ok {
		return
	}
	pruneCacheDir(s.cardIconUploadsDir(), uploadGalleryCapBytes, uploadGalleryMaxFiles,
		uploadedIconNameRe.MatchString,
		func(name string) string { return name },
		func(key string) bool { return key == keepName || refs[key] })
}
