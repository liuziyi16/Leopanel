package api

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeCacheFile(t *testing.T, dir, name string, size int, mtime time.Time) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(strings.Repeat("x", size)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

func cacheFileExists(dir, name string) bool {
	_, err := os.Stat(filepath.Join(dir, name))
	return err == nil
}

// Site-icon pairs (image + meta) evict together, oldest first, until
// the byte cap fits; unrelated files are untouched.
func TestPruneSiteIconCachePairs(t *testing.T) {
	srv, _, _, _ := mediaTestServer(t)
	dir := srv.iconsDir()
	now := time.Now()
	old := strings.Repeat("a", 32)
	mid := strings.Repeat("b", 32)
	newest := strings.Repeat("c", 32)
	writeCacheFile(t, dir, old+".png", 100, now.Add(-3*time.Hour))
	writeCacheFile(t, dir, old+".json", 10, now.Add(-3*time.Hour))
	writeCacheFile(t, dir, mid+".png", 100, now.Add(-2*time.Hour))
	writeCacheFile(t, dir, mid+".json", 10, now.Add(-2*time.Hour))
	writeCacheFile(t, dir, newest+".png", 100, now.Add(-time.Hour))
	writeCacheFile(t, dir, newest+".json", 10, now.Add(-time.Hour))
	writeCacheFile(t, dir, "unrelated.txt", 5000, now.Add(-4*time.Hour))

	// Cap fits only the newest pair (110 bytes).
	pruneCacheDir(dir, 150, 0, siteIconCacheFileRe.MatchString,
		func(name string) string { return name[:32] }, nil)

	if cacheFileExists(dir, old+".png") || cacheFileExists(dir, old+".json") {
		t.Fatal("oldest pair not evicted together")
	}
	if cacheFileExists(dir, mid+".png") || cacheFileExists(dir, mid+".json") {
		t.Fatal("mid pair not evicted")
	}
	if !cacheFileExists(dir, newest+".png") || !cacheFileExists(dir, newest+".json") {
		t.Fatal("newest pair wrongly evicted")
	}
	if !cacheFileExists(dir, "unrelated.txt") {
		t.Fatal("unmatched file touched")
	}
}

// Upload gallery: referenced uploads and the just-uploaded file are
// never evicted, even when they are the oldest; unreferenced ones go
// oldest-first past the count cap.
func TestPruneUploadedIconsKeepsReferenced(t *testing.T) {
	srv, _, _, _ := mediaTestServer(t)
	dir := srv.cardIconUploadsDir()
	now := time.Now()
	referenced := strings.Repeat("1", 64) + ".png"
	justUploaded := strings.Repeat("2", 64) + ".png"
	stale1 := strings.Repeat("3", 64) + ".png"
	stale2 := strings.Repeat("4", 64) + ".png"
	writeCacheFile(t, dir, referenced, 10, now.Add(-4*time.Hour))
	writeCacheFile(t, dir, stale1, 10, now.Add(-3*time.Hour))
	writeCacheFile(t, dir, stale2, 10, now.Add(-2*time.Hour))
	writeCacheFile(t, dir, justUploaded, 10, now.Add(-time.Hour))

	// Reference the oldest upload from a card.
	groups, err := srv.st.ListGroups()
	if err != nil || len(groups) == 0 {
		t.Fatalf("groups: %v", err)
	}
	card, err := validateCardInput(cardRequest{
		GroupID: groups[0].ID, Name: "Ref", Icon: "/api/card-icon/" + referenced,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.st.CreateCard(card); err != nil {
		t.Fatal(err)
	}

	// Count cap 2: referenced + just-uploaded stay, both stale go.
	refs, ok := srv.referencedUploads()
	if !ok {
		t.Fatal("referencedUploads failed")
	}
	pruneCacheDir(dir, 1<<30, 2, uploadedIconNameRe.MatchString,
		func(name string) string { return name },
		func(key string) bool {
			return key == justUploaded || refs[key]
		})

	if !cacheFileExists(dir, referenced) {
		t.Fatal("referenced upload evicted")
	}
	if !cacheFileExists(dir, justUploaded) {
		t.Fatal("just-uploaded file evicted")
	}
	if cacheFileExists(dir, stale1) || cacheFileExists(dir, stale2) {
		t.Fatal("unreferenced uploads not evicted past cap")
	}
}

// Under the caps nothing is touched.
func TestPruneCacheDirUnderCapNoop(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	writeCacheFile(t, dir, "a.svg", 10, now.Add(-time.Hour))
	writeCacheFile(t, dir, "b.svg", 10, now)
	pruneCacheDir(dir, 1000, 10,
		func(name string) bool { return strings.HasSuffix(name, ".svg") },
		func(name string) string { return name }, nil)
	if !cacheFileExists(dir, "a.svg") || !cacheFileExists(dir, "b.svg") {
		t.Fatal("files evicted under cap")
	}
}
