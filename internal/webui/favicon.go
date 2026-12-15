package webui

// Generated favicon fallbacks. The default tab icon used to be only an
// inline data: URI in index.html (no type attribute) and /favicon.ico
// fell through to the SPA shell (HTML 200) — browsers that don't take
// the data URI (or that probe /favicon.ico directly) showed the globe
// placeholder. Real files fix that: /favicon.svg (static, in dist),
// plus PNG/ICO rendered here in code so no binary assets need to be
// committed/pushed (push tooling is UTF-8 only).

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"math"
	"net/http"
	"strconv"
	"sync"
)

// pawIconPNG renders the paw logo (same geometry as favicon.svg,
// 64x64 viewBox) at the requested size, supersampled 4x.
func pawIconPNG(size int) []byte {
	const ss = 4
	big := size * ss
	img := image.NewRGBA(image.Rect(0, 0, big, big))
	scale := float64(big) / 64
	inRounded := func(x, y float64) bool {
		// rect 0..64 rx=16
		cx := math.Min(math.Max(x, 16), 48)
		cy := math.Min(math.Max(y, 16), 48)
		dx, dy := x-cx, y-cy
		return dx*dx+dy*dy <= 16*16
	}
	type ellipse struct{ cx, cy, rx, ry float64 }
	paw := []ellipse{{32, 40, 11, 9}, {16, 28, 5.5, 5.5}, {27, 21, 5.5, 5.5}, {39, 21, 5.5, 5.5}, {49, 28, 5.5, 5.5}}
	for py := 0; py < big; py++ {
		for px := 0; px < big; px++ {
			x := (float64(px) + 0.5) / scale
			y := (float64(py) + 0.5) / scale
			if !inRounded(x, y) {
				continue
			}
			// diagonal gradient #f59e0b -> #ea580c
			t := (x + y) / 128
			c := color.RGBA{
				R: uint8(245 + (234-245)*t),
				G: uint8(158 + (88-158)*t),
				B: uint8(11 + (12-11)*t),
				A: 255,
			}
			for _, e := range paw {
				dx := (x - e.cx) / e.rx
				dy := (y - e.cy) / e.ry
				if dx*dx+dy*dy <= 1 {
					c = color.RGBA{255, 255, 255, 255}
					break
				}
			}
			img.SetRGBA(px, py, c)
		}
	}
	// box downsample
	out := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			var r, g, b, a int
			for dy := 0; dy < ss; dy++ {
				for dx := 0; dx < ss; dx++ {
					c := img.RGBAAt(x*ss+dx, y*ss+dy)
					r += int(c.R) * int(c.A) / 255
					g += int(c.G) * int(c.A) / 255
					b += int(c.B) * int(c.A) / 255
					a += int(c.A)
				}
			}
			n := ss * ss
			alpha := a / n
			if alpha == 0 {
				continue
			}
			out.SetRGBA(x, y, color.RGBA{
				R: uint8(r * 255 / a), G: uint8(g * 255 / a), B: uint8(b * 255 / a),
				A: uint8(alpha),
			})
			_ = n
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, out)
	return buf.Bytes()
}

// pawICO wraps a 64px PNG in an ICO container (PNG-compressed entry,
// supported by all modern browsers).
func pawICO() []byte {
	pngBytes := pawIconPNG(64)
	var buf bytes.Buffer
	// ICONDIR
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0)) // reserved
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1)) // type: icon
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1)) // count
	// ICONDIRENTRY
	buf.WriteByte(64)                                       // width
	buf.WriteByte(64)                                       // height
	buf.WriteByte(0)                                        // palette
	buf.WriteByte(0)                                        // reserved
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))  // planes
	_ = binary.Write(&buf, binary.LittleEndian, uint16(32)) // bpp
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(pngBytes)))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(6+16)) // offset
	buf.Write(pngBytes)
	return buf.Bytes()
}

var (
	faviconOnce  sync.Once
	faviconFiles map[string]struct {
		body        []byte
		contentType string
	}
)

func generatedIcons() map[string]struct {
	body        []byte
	contentType string
} {
	faviconOnce.Do(func() {
		png192 := pawIconPNG(192)
		faviconFiles = map[string]struct {
			body        []byte
			contentType string
		}{
			"favicon.ico":                      {pawICO(), "image/x-icon"},
			"favicon.png":                      {png192, "image/png"},
			"apple-touch-icon.png":             {pawIconPNG(180), "image/png"},
			"apple-touch-icon-precomposed.png": {pawIconPNG(180), "image/png"},
			"icons/icon-192.png":               {png192, "image/png"},
			"icons/icon-512.png":               {pawIconPNG(512), "image/png"},
		}
	})
	return faviconFiles
}

// serveGeneratedIcon answers the conventional icon paths with real
// icon bytes instead of the SPA shell. Returns false if not an icon path.
func serveGeneratedIcon(w http.ResponseWriter, r *http.Request, clean string) bool {
	icon, ok := generatedIcons()[clean]
	if !ok {
		return false
	}
	h := w.Header()
	h.Set("Content-Type", icon.contentType)
	h.Set("Cache-Control", "public, max-age=604800, stale-while-revalidate=86400")
	h.Set("Content-Length", strconv.Itoa(len(icon.body)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(icon.body)
	}
	return true
}

// PawIconPNG / PawICO expose the built-in paw rendering for the api
// package's dynamic branding icon endpoints (custom logo -> rendered
// PNG uploaded by the browser; no custom logo -> paw fallback).
func PawIconPNG(size int) []byte { return pawIconPNG(size) }
func PawICO() []byte             { return pawICO() }
