package api

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/liuziyi16/leopanel/internal/store"
)

// Cached notification images survive the origin: bytes come from disk
// without any fetch, identical content from two URLs is one file,
// and deleting the last referencing notification cleans both up.
func TestNotificationImageCacheHitAndCleanup(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := New(st, nil, "/nonexistent/docker.sock")
	png := []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 1, 2, 3}
	urlA := "http://192.168.1.10:8096/poster.jpg"
	urlB := "http://192.168.1.11:8096/same.jpg"

	s.storeNotificationImage(notificationURLHash(urlA), png)
	s.storeNotificationImage(notificationURLHash(urlB), png)

	entries, err := st.ListNotificationImageCache()
	if err != nil || len(entries) != 2 {
		t.Fatalf("cache entries: %v %v", entries, err)
	}
	if entries[0].FileName != entries[1].FileName {
		t.Fatal("same content must dedupe to one file")
	}
	files, _ := os.ReadDir(s.notificationImageDir())
	if len(files) != 1 {
		t.Fatalf("files on disk=%d, want 1", len(files))
	}

	// Cache hit: no origin fetch (host is unreachable in tests).
	body, ct, err := s.notificationImageBytes(context.Background(), urlA)
	if err != nil || len(body) != len(png) || ct != "image/png" {
		t.Fatalf("cache hit: %v %q %v", body, ct, err)
	}

	// Cleanup only after the last referencing notification is gone.
	n, _, err := st.CreateNotification(store.Notification{
		Category: "external", Source: "Emby", Title: "新入库", ImageURL: urlA,
	})
	if err != nil {
		t.Fatal(err)
	}
	s.cleanupNotificationImages([]string{urlA})
	if _, ok, _ := st.GetNotificationImageCache(notificationURLHash(urlA)); !ok {
		t.Fatal("referenced image must not be cleaned")
	}
	if _, urls, err := st.DeleteNotificationsReturningImages([]int64{n.ID}); err != nil {
		t.Fatal(err)
	} else {
		s.cleanupNotificationImages(urls)
	}
	if _, ok, _ := st.GetNotificationImageCache(notificationURLHash(urlA)); ok {
		t.Fatal("unreferenced cache entry must be dropped")
	}
	// Shared file survives while urlB still maps to it.
	if _, err := os.Stat(filepath.Join(s.notificationImageDir(), entries[0].FileName)); err != nil {
		t.Fatalf("shared file must survive: %v", err)
	}
	s.cleanupNotificationImages([]string{urlB})
	if _, err := os.Stat(filepath.Join(s.notificationImageDir(), entries[0].FileName)); !os.IsNotExist(err) {
		t.Fatalf("last reference gone, file must be removed: %v", err)
	}
}

// LRU: entries beyond the cap are evicted oldest-use first.
func TestNotificationImageCacheLRU(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := New(st, nil, "/nonexistent/docker.sock")
	os.MkdirAll(s.notificationImageDir(), 0o755)
	old := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)
	now := time.Now().UTC().Format(time.RFC3339)
	for _, e := range []store.NotificationImageCacheEntry{
		{URLHash: "old", FileName: "oldfile", Size: notifyImageCacheCap, LastUsedAt: old},
		{URLHash: "new", FileName: "newfile", Size: 1024, LastUsedAt: now},
	} {
		os.WriteFile(filepath.Join(s.notificationImageDir(), e.FileName), []byte("x"), 0o644)
		if err := st.PutNotificationImageCache(e); err != nil {
			t.Fatal(err)
		}
	}
	s.pruneNotificationImageCache()
	if _, ok, _ := st.GetNotificationImageCache("old"); ok {
		t.Fatal("LRU entry must be evicted over cap")
	}
	if _, ok, _ := st.GetNotificationImageCache("new"); !ok {
		t.Fatal("recent entry must stay")
	}
	if _, err := os.Stat(filepath.Join(s.notificationImageDir(), "oldfile")); !os.IsNotExist(err) {
		t.Fatal("evicted file must be removed")
	}
}
