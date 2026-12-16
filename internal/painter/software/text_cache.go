package software

import (
	"container/list"
	"image"
	"image/color"

	"github.com/Uzer007-admin/granio/v3"
	"github.com/Uzer007-admin/granio/v3/internal/painter"
)

const (
	maxBackgroundShare = 8
)

const (
	bitmapCacheEntries = 256
	bitmapCacheBytes   = 4 << 20
)

type textBitmapKey struct {
	text          string
	font          *painter.FontCacheItem
	style         granio.TextStyle
	color         color.RGBA64
	width, height int
	scale, size   float32
}

type rectangleBitmapKey struct {
	width, height, pad, scale, strokeWidth float32
	corners                                granio.CornerRadii
	fill, stroke                           color.RGBA64
}

type gradientBitmapKey struct {
	width, height int
	start, end    color.RGBA64
	radial        bool
	x, y          uint64 // angle for linear gradients, center offsets for radial
}

func bitmapColor(c color.Color) color.RGBA64 {
	if c == nil {
		return color.RGBA64{}
	}
	r, g, b, a := c.RGBA()
	return color.RGBA64{R: uint16(r & 0xffff), G: uint16(g & 0xffff), B: uint16(b & 0xffff), A: uint16(a & 0xffff)}
}

type cachedBitmap struct {
	key    any
	pixels image.Image
	bytes  int
}

// Labels, control backgrounds and gradients share a per-window budget. Only
// value keys are retained, never widgets or their positions in the tree.
type bitmapCache struct {
	text  painter.TextRasterizer
	order list.List
	items map[any]*list.Element
	bytes int
}

func (c *bitmapCache) get(key any) image.Image {
	if hit := c.items[key]; hit != nil {
		c.order.MoveToFront(hit)
		return hit.Value.(cachedBitmap).pixels
	}
	return nil
}

func (c *bitmapCache) add(key any, pixels image.Image) {
	var bytes int
	switch src := pixels.(type) {
	case *image.RGBA:
		bytes = len(src.Pix)
	case *image.NRGBA:
		bytes = len(src.Pix)
	default:
		return
	}
	if key != key { //nolint:revive // Составной ключ с NaN нельзя удалить из map.
		return
	}
	if label, ok := key.(textBitmapKey); ok {
		bytes += len(label.text)
	} else if bytes > bitmapCacheBytes/maxBackgroundShare {
		// Leave room for the visible labels even with a large panel.
		return
	}
	if bytes > bitmapCacheBytes {
		return
	}
	if c.items == nil {
		c.items = make(map[any]*list.Element)
	}
	for len(c.items) >= bitmapCacheEntries || c.bytes+bytes > bitmapCacheBytes {
		tail := c.order.Back()
		old, ok := c.order.Remove(tail).(cachedBitmap)
		if !ok {
			*c = bitmapCache{}
			return
		}
		delete(c.items, old.key)
		c.bytes -= old.bytes
	}
	c.items[key] = c.order.PushFront(cachedBitmap{key: key, pixels: pixels, bytes: bytes})
	c.bytes += bytes
}
