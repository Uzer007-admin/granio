package gl

import (
	"bytes"
	"image"

	"github.com/Uzer007-admin/granio/v3/canvas"
	paint "github.com/Uzer007-admin/granio/v3/internal/painter"
)

const (
	sparseUploadThreshold = 256 << 10
)

type pixelRows struct {
	pix      []byte
	stride   int
	straight bool
}

func sourceRows(img image.Image) pixelRows {
	switch i := img.(type) {
	case *image.RGBA:
		return pixelRows{pix: i.Pix, stride: i.Stride}
	case *image.NRGBA:
		return pixelRows{pix: i.Pix, stride: i.Stride, straight: true}
	}
	return pixelRows{}
}

func (src pixelRows) copyTo(dst []byte, row, height int) {
	if src.stride == row {
		copy(dst, src.pix[:row*height])
		return
	}
	for y := range height {
		copy(dst[y*row:][:row], src.pix[y*src.stride:][:row])
	}
}

// A redefinition (including a size or filter change) has no previous pixels.
// Only a refresh of the same raster can reuse a snapshot.
func (u *textureUpload) upload(ctx context, img image.Image, w, h int, update *canvas.Raster) {
	previous := u.owner
	u.owner = nil
	var data []byte
	src := sourceRows(img)
	if src.pix != nil && update != nil && w <= maxUploadBuffer/4 && h > maxUploadBuffer/(4*w) && h <= maxRasterSnapshot/(4*w) {
		if u.sparseUpload(ctx, src, w, h, update, previous == update && u.straight == src.straight) {
			return
		}
	} else {
		u.history = nil
	}
	if src.pix != nil && h > 1 && w <= maxUploadBuffer/4 {
		rows := maxUploadBuffer / (4 * w)
		switch {
		case h > rows:
			if src.stride != w*4 || (src.straight && !paint.OpaquePixels(src.pix, src.stride, image.Pt(w, h))) {
				if update == nil {
					ctx.TexImage2D(texture2D, 0, w, h, colorFormatRGBA, unsignedByte, nil)
				}
				u.uploadBands(ctx, src, w, h, rows)
				return
			}
			// Packed, premultiplied images can go directly to the driver.
			data = src.pix[:4*w*h]
		case update != nil:
			u.updateRows(ctx, src, w, h, previous == update && u.straight == src.straight)
			u.owner, u.straight = update, src.straight
			return
		}
	}
	if data == nil {
		data, _, _ = u.prepare(img)
	}
	if update != nil {
		ctx.TexSubImage2D(texture2D, 0, 0, 0, w, h, colorFormatRGBA, unsignedByte, data)
	} else {
		ctx.TexImage2D(texture2D, 0, w, h, colorFormatRGBA, unsignedByte, data)
	}
}

// Upload consecutive bands using one bounded buffer, including the short tail.
func (u *textureUpload) uploadBands(ctx context, src pixelRows, w, h, rows int) {
	buf := u.buffer(w, rows)
	for y := 0; y < h; y += rows {
		n := min(rows, h-y)
		band := src
		band.pix = src.pix[y*src.stride:]
		data := buf.Pix[:4*w*n]
		band.pack(data, w, n)
		ctx.TexSubImage2D(texture2D, 0, 0, y, w, n, colorFormatRGBA, unsignedByte, data)
	}
}

func (src pixelRows) pack(dst []byte, w, h int) {
	if !src.straight {
		src.copyTo(dst, 4*w, h)
		return
	}
	rect := image.Rect(0, 0, w, h)
	paint.PremultiplyNRGBA(&image.RGBA{Pix: dst, Stride: w * 4, Rect: rect},
		&image.NRGBA{Pix: src.pix, Stride: src.stride, Rect: rect})
}

// Compare the original bytes, even when a generator edits the same image in
// place. Stop at the first differing row from either end. A full update with
// both edge rows changed only pays for two comparisons.
func (u *textureUpload) updateRows(ctx context, src pixelRows, w, h int, known bool) {
	row := 4 * w
	mirror := u.buffer(w, h).Pix
	top, bottom := 0, h
	matches := func(y int) bool {
		return bytes.Equal(mirror[y*row:][:row], src.pix[y*src.stride:][:row])
	}
	// When a stream becomes sparse, rebuild the entire mirror once before
	// allowing a comparison to omit any interior pixels.
	if known && !u.edgesOnly {
		for top < h && matches(top) {
			top++
		}
		if top == h {
			return
		}
		for bottom > top+1 && matches(bottom-1) {
			bottom--
		}
		if bottom == top+1 {
			src.sendSpan(ctx, mirror, w, top, bottom)
			return
		}
		// With widely separated edits, two or three short transfers
		// can be cheaper than one large one. The middle row only
		// gates a full byte comparison, never a skipped upload.
		if (bottom-top)*row >= sparseUploadThreshold && matches((top+bottom)/2) && src.sendChanges(ctx, mirror, w, h) {
			return
		}
	}
	// Dense streams that replace both edges need the whole height.
	// Keep just the two rows required to detect that case next time.
	// Padded RGBA already produces a complete mirror while packing.
	if known && top == 0 && bottom == h && (src.straight || src.stride == row) &&
		(!u.edgesOnly || !matches(0) && !matches(h-1)) {
		data := src.pix[:row*h]
		if src.straight && (src.stride != row || !paint.OpaquePixels(src.pix, src.stride, image.Pt(w, h))) {
			src.pack(mirror, w, h)
			data = mirror
		}
		ctx.TexSubImage2D(texture2D, 0, 0, 0, w, h, colorFormatRGBA, unsignedByte, data)
		copy(mirror[:row], src.pix[:row])
		copy(mirror[(h-1)*row:], src.pix[(h-1)*src.stride:][:row])
		u.edgesOnly = true
		return
	}
	u.edgesOnly = false
	src.sendRows(ctx, mirror, w, top, bottom)
}
