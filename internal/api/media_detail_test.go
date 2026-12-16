package api

import (
	"testing"

	"github.com/liuziyi16/leopanel/internal/widgets"
)

func TestValidateMediaDetailRequest(t *testing.T) {
	good := widgets.MediaDetailRequest{
		SourceID: "tencent", NativeID: "cid-1", Kind: "tv", Title: "剧集",
		Year: "2026", Rating: 8.5,
		PosterURL: "/api/media/poster?u=https%3A%2F%2Fpuui.qpic.cn%2Fx.jpg",
		URL:       "https://v.qq.com/x/cover/cid-1.html",
	}
	if err := validateMediaDetailRequest(&good); err != nil {
		t.Fatal(err)
	}
	if good.PosterURL == "" || good.URL == "" {
		t.Fatalf("valid fallbacks stripped: %+v", good)
	}

	// Unsafe display fallbacks are dropped, never fetched.
	unsafe := widgets.MediaDetailRequest{
		SourceID: "cctv", NativeID: "VSET1", Kind: "tv", Title: "剧集",
		PosterURL: "https://evil.example.com/x.jpg",
		URL:       "https://evil.example.com/watch",
	}
	if err := validateMediaDetailRequest(&unsafe); err != nil {
		t.Fatal(err)
	}
	if unsafe.PosterURL != "" || unsafe.URL != "" {
		t.Fatalf("unsafe fallbacks kept: %+v", unsafe)
	}

	for _, bad := range []widgets.MediaDetailRequest{
		{SourceID: "nope", Kind: "tv", Title: "x"},
		{SourceID: "tmdb", NativeID: "../etc", Kind: "movies", Title: "x"},
		{SourceID: "tmdb", NativeID: "1", Kind: "books", Title: "x"},
		{SourceID: "tmdb", NativeID: "1", Kind: "movies", Title: ""},
		{SourceID: "tmdb", NativeID: "1", Kind: "movies", Title: "x", Year: "26"},
	} {
		req := bad
		if err := validateMediaDetailRequest(&req); err == nil {
			t.Errorf("invalid request accepted: %+v", bad)
		}
	}
}
