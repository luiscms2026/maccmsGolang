package captcha

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"math"
)

// glyphW/glyphH are the base bitmap-font glyph dimensions (a 5x7 pixel font).
const (
	glyphW = 5
	glyphH = 7
)

// bitmapFont5x7 is a compact 5x7 pixel font for the ASCII digits and uppercase
// letters. Each glyph is 7 rows of 5 bits, bit 4 = leftmost column. It is the
// self-contained stand-in for v11's GD built-in bitmap font (the repo ships no
// TTF resources, so no external font is pulled in). Lowercase characters are
// drawn with their uppercase glyph — the answer hash is case-insensitive
// (sha256 of the uppercase code), so the rendered shape stays consistent with
// what a user can type.
var bitmapFont5x7 = map[byte][glyphH]byte{
	'0': {0x0E, 0x11, 0x13, 0x15, 0x19, 0x11, 0x0E},
	'1': {0x04, 0x0C, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'2': {0x0E, 0x11, 0x01, 0x02, 0x04, 0x08, 0x1F},
	'3': {0x1F, 0x02, 0x04, 0x02, 0x01, 0x11, 0x0E},
	'4': {0x02, 0x06, 0x0A, 0x12, 0x1F, 0x02, 0x02},
	'5': {0x1F, 0x10, 0x1E, 0x01, 0x01, 0x11, 0x0E},
	'6': {0x06, 0x08, 0x10, 0x1E, 0x11, 0x11, 0x0E},
	'7': {0x1F, 0x01, 0x02, 0x04, 0x08, 0x08, 0x08},
	'8': {0x0E, 0x11, 0x11, 0x0E, 0x11, 0x11, 0x0E},
	'9': {0x0E, 0x11, 0x11, 0x0F, 0x01, 0x02, 0x0C},
	'A': {0x0E, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
	'B': {0x1E, 0x11, 0x11, 0x1E, 0x11, 0x11, 0x1E},
	'C': {0x0E, 0x11, 0x10, 0x10, 0x10, 0x11, 0x0E},
	'D': {0x1C, 0x12, 0x11, 0x11, 0x11, 0x12, 0x1C},
	'E': {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x1F},
	'F': {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x10},
	'G': {0x0E, 0x11, 0x10, 0x17, 0x11, 0x11, 0x0F},
	'H': {0x11, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
	'I': {0x0E, 0x04, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'J': {0x07, 0x02, 0x02, 0x02, 0x02, 0x12, 0x0C},
	'K': {0x11, 0x12, 0x14, 0x18, 0x14, 0x12, 0x11},
	'L': {0x10, 0x10, 0x10, 0x10, 0x10, 0x10, 0x1F},
	'M': {0x11, 0x1B, 0x15, 0x15, 0x11, 0x11, 0x11},
	'N': {0x11, 0x11, 0x19, 0x15, 0x13, 0x11, 0x11},
	'O': {0x0E, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E},
	'P': {0x1E, 0x11, 0x11, 0x1E, 0x10, 0x10, 0x10},
	'Q': {0x0E, 0x11, 0x11, 0x11, 0x15, 0x12, 0x0D},
	'R': {0x1E, 0x11, 0x11, 0x1E, 0x14, 0x12, 0x11},
	'S': {0x0F, 0x10, 0x10, 0x0E, 0x01, 0x01, 0x1E},
	'T': {0x1F, 0x04, 0x04, 0x04, 0x04, 0x04, 0x04},
	'U': {0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E},
	'V': {0x11, 0x11, 0x11, 0x11, 0x11, 0x0A, 0x04},
	'W': {0x11, 0x11, 0x11, 0x15, 0x15, 0x15, 0x0A},
	'X': {0x11, 0x11, 0x0A, 0x04, 0x0A, 0x11, 0x11},
	'Y': {0x11, 0x11, 0x0A, 0x04, 0x04, 0x04, 0x04},
	'Z': {0x1F, 0x01, 0x02, 0x04, 0x08, 0x10, 0x1F},
}

// glyphFor returns the glyph for c: uppercase for letters (case-insensitive
// visual, matching the hash), the fixed box for any other byte.
func glyphFor(c byte) [glyphH]byte {
	if c >= 'a' && c <= 'z' {
		c = c - 'a' + 'A'
	}
	if g, ok := bitmapFont5x7[c]; ok {
		return g
	}
	return [glyphH]byte{0x1F, 0x11, 0x11, 0x11, 0x11, 0x11, 0x1F}
}

// glyphScale maps the configurable font_size to a whole-number pixel scale of
// the 5x7 base font (v11 scales its 9x15 GD glyphs by font_size/16; the exact
// scale factor is a presentation detail, only "larger value = larger glyph"
// matters).
func glyphScale(fontSize int) int {
	switch {
	case fontSize <= 8:
		return 1
	case fontSize <= 24:
		return 2
	case fontSize <= 40:
		return 3
	default:
		return 4
	}
}

// ink is the glyph colour (a fixed dark blue-grey; v11 draws each glyph in a
// random dark colour — the exact hue is not part of the contract, so the pure
// slice uses a constant to keep rendering deterministic).
var ink = color.RGBA{R: 40, G: 60, B: 90, A: 255}

// background mirrors v11 CaptchaService::render's light fill.
var background = color.RGBA{R: 243, G: 251, B: 254, A: 255}

// renderPNG renders the code to a PNG. Noise dots and the interference curve
// are drawn only when requested (default off) and read their pseudo-random
// values from r; on a short read they degrade to zeros (visual-only, never an
// error).
func renderPNG(code string, fontSize int, useNoise, useCurve bool, r io.Reader) ([]byte, error) {
	scale := glyphScale(fontSize)
	gap := scale
	padX := scale * 2
	padY := scale * 2

	n := len(code)
	if n < 1 {
		n = 1
	}
	width := padX*2 + n*(glyphW*scale) + (n-1)*gap
	height := padY*2 + glyphH*scale

	img := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(img, img.Bounds(), &image.Uniform{C: background}, image.Point{}, draw.Src)

	if useCurve {
		drawCurve(img, r)
	}
	if useNoise {
		drawNoise(img, r)
	}

	x := padX
	for i := 0; i < len(code); i++ {
		g := glyphFor(code[i])
		for row := 0; row < glyphH; row++ {
			bits := g[row]
			for col := 0; col < glyphW; col++ {
				if bits&(1<<(glyphW-1-col)) != 0 {
					fillRect(img, x+col*scale, padY+row*scale, scale, scale)
				}
			}
		}
		x += glyphW*scale + gap
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// fillRect paints a scale x scale block at (x0, y0).
func fillRect(img *image.RGBA, x0, y0, w, h int) {
	for y := y0; y < y0+h; y++ {
		for x := x0; x < x0+w; x++ {
			img.Set(x, y, ink)
		}
	}
}

// drawNoise paints 40 light dots, mirroring v11 CaptchaService::drawNoise.
func drawNoise(img *image.RGBA, r io.Reader) {
	w := img.Bounds().Dx()
	h := img.Bounds().Dy()
	for i := 0; i < 40; i++ {
		b := readNBytes(r, 3)
		x := int(b[0]) % w
		y := int(b[1]) % h
		shade := uint8(150 + int(b[2])%76)
		img.Set(x, y, color.RGBA{R: shade, G: shade, B: shade, A: 255})
	}
}

// drawCurve paints a single sine interference line, mirroring v11
// CaptchaService::drawCurve.
func drawCurve(img *image.RGBA, r io.Reader) {
	w := img.Bounds().Dx()
	h := img.Bounds().Dy()
	b := readNBytes(r, 3)
	amplitude := 1 + int(b[0])%max(1, h/3)
	period := max(1, w) + int(b[1])%max(1, w)
	phase := int(b[2]) % 100
	shade := uint8(100 + int(b[2])%51)

	for x := 0; x < w; x++ {
		y := int(float64(amplitude)*math.Sin(2*math.Pi*float64(x)/float64(period)+float64(phase)/100.0) + float64(h)/2.0)
		if y >= 0 && y < h {
			img.Set(x, y, color.RGBA{R: shade, G: shade, B: shade, A: 255})
		}
		if y+1 >= 0 && y+1 < h {
			img.Set(x, y+1, color.RGBA{R: shade, G: shade, B: shade, A: 255})
		}
	}
}

// readNBytes reads n bytes from r for visual-only randomness; a short read
// degrades to zeros (never an error — noise/curve are cosmetic).
func readNBytes(r io.Reader, n int) []byte {
	b := make([]byte, n)
	_, _ = io.ReadFull(r, b)
	return b
}
