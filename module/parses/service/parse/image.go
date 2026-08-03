package parse

import (
	"bytes"
	"image/png"
	"log/slog"
)

// compressPNG re-encodes a page image at maximum compression. Same pixels, same
// resolution — liteparse's PNGs are simply not well compressed, and a measured
// page dropped from 488 KB to 264 KB this way with no quality change.
//
// Anything unexpected returns the original bytes: a smaller image is an
// optimisation, never a reason to lose a page.
func compressPNG(raw []byte) []byte {
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		slog.Warn("page image is not decodable png, storing as received", "error", err)
		return raw
	}

	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(&buf, img); err != nil {
		slog.Warn("page image re-encode failed, storing as received", "error", err)
		return raw
	}

	if buf.Len() >= len(raw) {
		return raw
	}
	return buf.Bytes()
}
