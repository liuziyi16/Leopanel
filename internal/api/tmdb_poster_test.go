package api

import (
	"bytes"
	"io"
	"net/http"
	"testing"
)

func posterResp(contentType string, body []byte) *http.Response {
	return &http.Response{
		StatusCode: 200,
		Header:     http.Header{"Content-Type": []string{contentType}},
		Body:       io.NopCloser(bytes.NewReader(body)),
	}
}

var (
	jpegBody = append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, make([]byte, 64)...)
	pngBody  = append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'}, make([]byte, 64)...)
	webpBody = append([]byte("RIFF\x40\x00\x00\x00WEBPVP8 "), make([]byte, 64)...)
	htmlBody = []byte("<!DOCTYPE html><html><body>error</body></html>")
)

func TestReadPosterResponseOctetStreamSniff(t *testing.T) {
	for _, tc := range []struct {
		name string
		ct   string
		body []byte
		want string // "" = reject
	}{
		{"octet jpeg", "application/octet-stream", jpegBody, "image/jpeg"},
		{"octet png", "application/octet-stream", pngBody, "image/png"},
		{"octet webp", "application/octet-stream", webpBody, "image/webp"},
		{"missing ct jpeg", "", jpegBody, "image/jpeg"},
		{"octet html rejected", "application/octet-stream", htmlBody, ""},
		{"octet json rejected", "application/octet-stream", []byte(`{"errcode":1100}`), ""},
		{"declared image kept", "image/jpeg", jpegBody, "image/jpeg"},
		{"declared html rejected", "text/html", htmlBody, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entry, err := readPosterResponse(posterResp(tc.ct, tc.body))
			if tc.want == "" {
				if err == nil {
					t.Fatalf("expected reject, got %+v", entry)
				}
				return
			}
			if err != nil {
				t.Fatalf("expected accept: %v", err)
			}
			if entry.contentType != tc.want {
				t.Fatalf("contentType = %q, want %q", entry.contentType, tc.want)
			}
		})
	}
}
