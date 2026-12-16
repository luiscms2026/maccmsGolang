package upload

import (
	"bytes"
	"errors"
	"image/gif"
	"image/jpeg"
	"image/png"

	"golang.org/x/image/webp"
)

// errUnsupportedMime is an internal recode failure for a MIME outside the four
// recodable formats; the caller maps it to upload_image_recode_failed. It never
// surfaces as-is because storeImage already guards with supportsMime first.
var errUnsupportedMime = errors.New("upload: unsupported image mime for recode")

// imageRecoder is the Go slice of v11 ImageRecoder: decode the sniffed image
// format and re-encode it in the same format, so any non-pixel payload (EXIF,
// ICC profile, JPEG COM comment, PNG tEXt/iTXt) that was not decoded is dropped
// — the produced bytes contain only pixel data. The final extension/MIME come
// from the actually decoded format, never the claimed extension.
//
// Known limitation vs v11: Go's stdlib + x/image can decode but not encode
// WebP. A WebP upload is therefore validated by a full decode (so a corrupt or
// non-WebP payload is rejected) but its bytes pass through unchanged — the
// metadata strip for WebP is deferred. The animated-frame limits of v11
// ImageRecoder (upload_gif_too_complex / upload_webp_too_complex) are likewise
// out of scope for this slice; any decode/encode failure maps to
// upload_image_recode_failed by the caller.
type imageRecoder struct{}

// mimeToExt mirrors v11 ImageRecoder::MIME_TO_EXT: the four recodable formats
// and their target extension.
var mimeToExt = map[string]string{
	"image/jpeg": "jpg",
	"image/png":  "png",
	"image/gif":  "gif",
	"image/webp": "webp",
}

// supportsMime reports whether mime is a recodable image format.
func supportsMime(mime string) bool {
	_, ok := mimeToExt[mime]
	return ok
}

// recodeResult is the output of a successful recode: the (possibly re-encoded)
// bytes plus the format they are actually in.
type recodeResult struct {
	bytes []byte
	ext   string
	mime  string
}

// recode decodes and re-encodes data in the format named by mime (already
// normalised). It returns nil when the content cannot be decoded/re-encoded —
// finfo said it was this MIME but the decoder could not open it, which is
// exactly the "decode failure is rejection" rule (v11 取舍 3).
func (imageRecoder) recode(data []byte, mime string, quality int) (*recodeResult, error) {
	switch mime {
	case "image/jpeg":
		img, err := jpeg.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: clampQuality(quality)}); err != nil {
			return nil, err
		}
		return &recodeResult{bytes: buf.Bytes(), ext: "jpg", mime: "image/jpeg"}, nil

	case "image/png":
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		// v11 maps quality (1-100, higher=better) to compression level (0-9,
		// higher=smaller) in the opposite direction; PNG has no quality knob.
		compression := png.CompressionLevel((100 - clampQuality(quality)) * 9 / 100)
		if compression < 0 {
			compression = 0
		}
		if compression > 9 {
			compression = 9
		}
		var buf bytes.Buffer
		if err := (&png.Encoder{CompressionLevel: compression}).Encode(&buf, img); err != nil {
			return nil, err
		}
		return &recodeResult{bytes: buf.Bytes(), ext: "png", mime: "image/png"}, nil

	case "image/gif":
		return recodeGIF(data)

	case "image/webp":
		// Decode validates the payload is a genuine WebP. There is no WebP
		// encoder in stdlib/x/image, so the bytes pass through unchanged.
		if _, err := webp.Decode(bytes.NewReader(data)); err != nil {
			return nil, err
		}
		return &recodeResult{bytes: append([]byte(nil), data...), ext: "webp", mime: "image/webp"}, nil

	default:
		return nil, errUnsupportedMime
	}
}

// recodeGIF re-encodes a GIF, preserving animation when the all-frames decoder
// can open it and falling back to the single-frame decoder otherwise (v11
// processGif → processStaticGif fallback). Re-encoding drops any non-pixel
// chunks.
func recodeGIF(data []byte) (*recodeResult, error) {
	if anim, err := gif.DecodeAll(bytes.NewReader(data)); err == nil {
		var buf bytes.Buffer
		if err := gif.EncodeAll(&buf, anim); err == nil {
			return &recodeResult{bytes: buf.Bytes(), ext: "gif", mime: "image/gif"}, nil
		}
	}
	img, err := gif.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := gif.Encode(&buf, img, nil); err != nil {
		return nil, err
	}
	return &recodeResult{bytes: buf.Bytes(), ext: "gif", mime: "image/gif"}, nil
}

// clampQuality clamps a quality value into the 1-100 range JPEG/PNG derive
// their parameters from (v11 config.image_quality bounds).
func clampQuality(q int) int {
	if q < 1 {
		return 1
	}
	if q > 100 {
		return 100
	}
	return q
}
