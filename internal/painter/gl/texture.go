package gl

import (
	"errors"
	"fmt"
	"image"
	"image/draw"
	"math"
	"sync"

	"github.com/Uzer007-admin/granio/v3"
	"github.com/Uzer007-admin/granio/v3/canvas"
	"github.com/Uzer007-admin/granio/v3/internal/cache"
	paint "github.com/Uzer007-admin/granio/v3/internal/painter"
	"github.com/Uzer007-admin/granio/v3/internal/painter/geom"
	"github.com/Uzer007-admin/granio/v3/theme"
)

const (
	textureChannelShift = 8
)

const floatEqualityThreshold = 1e-9

var noTexture = Texture(cache.NoTexture)

type clippedTextTexture struct {
	texture       Texture
	offset        int
	width, height int
	scale         float32
}

func (t clippedTextTexture) covers(offset, width, height int, scale float32) bool {
	return t.height == height && t.scale == scale &&
		t.offset <= offset && t.offset+t.width >= offset+width
}

func textTextureWindow(visibleOffset, visibleWidth, fullWidth, maxWidth int) (offset, width int) {
	width = maxWidth
	if fullWidth < width {
		width = fullWidth
	}
	if visibleWidth > width {
		visibleWidth = width
	}
	offset = visibleOffset - (width-visibleWidth)/2
	if offset < 0 {
		offset = 0
	}
	if maxOffset := fullWidth - width; offset > maxOffset {
		offset = maxOffset
	}
	return offset, width
}

// Texture represents an uploaded GL texture
type Texture cache.TextureType

// A retained frame can discard cache entries before it needs to draw.
// Wait for an actual GL operation before activating the context.
func (p *painter) requireContext() {
	if bind := p.bindContext; bind != nil {
		p.bindContext = nil
		bind()
	}
}

func (p *painter) deleteTexture(tex Texture) {
	p.requireContext()
	// A driver may immediately reuse the deleted name on any unit.
	for i, t := range p.bindings.textures {
		if p.bindings.bound[i] && sameTexture(t, tex) {
			p.bindings.bound[i] = false
			p.bindings.textures[i] = noTexture
		}
	}
	p.ctx.DeleteTexture(tex)
	p.logError()
}

func (p *painter) freeTexture(obj granio.CanvasObject) {
	texture, ok := cache.GetTexture(obj)
	if !ok {
		return
	}

	if cache.IsValid(texture) {
		p.deleteTexture(Texture(texture))
	}
	cache.DeleteTexture(obj)
}

func (p *painter) getTexture(object granio.CanvasObject, creator func(canvasObject granio.CanvasObject) Texture) (Texture, error) {
	if t, ok := object.(*canvas.Text); ok {
		custom := ""
		if t.FontSource != nil {
			custom = t.FontSource.Name()
		}
		ent := cache.FontCacheEntry{Color: t.Color, Canvas: p.canvas}
		ent.Text = t.Text
		ent.Size = t.TextSize
		ent.Style = t.TextStyle
		ent.Source = custom

		texture, ok := cache.GetTextTexture(ent)

		if !ok {
			tex := creator(object)
			if glDebug {
				count(&p.stats.textures, object, 1)
			}
			texture = cache.TextureType(tex)
			cache.SetTextTexture(ent, texture, p.canvas, func() {
				p.deleteTexture(tex)
			})
		}

		return Texture(texture), nil
	}

	texture, ok := cache.GetTexture(object)

	if !ok {
		texture = cache.TextureType(creator(object))
		if glDebug {
			count(&p.stats.textures, object, 1)
		}
		cache.SetTexture(object, texture, p.canvas)
	}
	if !cache.IsValid(texture) {
		return noTexture, errors.New("no texture available")
	}
	return Texture(texture), nil
}

func textureSize(img image.Image) (width, height int) {
	if img == nil || img.Bounds().Empty() {
		return 0, 0
	}
	if _, ok := img.(*image.Uniform); ok {
		return 1, 1
	}
	size := img.Bounds().Size()
	return size.X, size.Y
}

func (p *painter) imgToTexture(img image.Image, textureFilter canvas.ImageScale) Texture {
	w, h := textureSize(img)
	if w == 0 {
		return noTexture
	}
	var upload textureUpload
	defer upload.release()
	texture := p.newTexture(textureFilter)
	upload.upload(p.ctx, img, w, h, nil)
	p.logError()
	return texture
}

func (u *textureUpload) prepare(img image.Image) (data []byte, width, height int) {
	if img == nil {
		return nil, 0, 0
	}
	if i, ok := img.(*image.Uniform); ok {
		r, g, b, a := i.RGBA()
		return []byte{uint8((r >> textureChannelShift) & 0xff), uint8((g >> textureChannelShift) & 0xff), uint8((b >> textureChannelShift) & 0xff), uint8((a >> textureChannelShift) & 0xff)}, 1, 1
	}
	rgba := u.rgba(img)
	if len(rgba.Pix) == 0 {
		return nil, 0, 0
	}
	return u.pixels(&rgba), rgba.Rect.Dx(), rgba.Rect.Dy()
}

// Only converted or non-contiguous images need staging. Never return the
// caller's memory to the pool. GL consumes client pixels before returning.
var uploadBuffers sync.Pool

const maxUploadBuffer = 2 << 20

type textureUpload struct {
	scratch   *image.RGBA
	owner     *canvas.Raster
	straight  bool
	edgesOnly bool
	history   *rasterHistory
}

func (u *textureUpload) buffer(w, h int) *image.RGBA {
	rect := image.Rect(0, 0, w, h)
	if h <= 0 || w <= 0 || w > maxUploadBuffer/4/h {
		return image.NewRGBA(rect)
	}
	if u.scratch == nil {
		u.scratch, _ = uploadBuffers.Get().(*image.RGBA)
	}
	n := 4 * w * h
	if u.scratch == nil || cap(u.scratch.Pix) < n {
		u.scratch = image.NewRGBA(rect)
	} else {
		*u.scratch = image.RGBA{Pix: u.scratch.Pix[:n], Stride: 4 * w, Rect: rect}
	}
	return u.scratch
}

func (u *textureUpload) release() {
	u.owner = nil
	u.history = nil
	u.releaseScratch()
}

func (u *textureUpload) releaseScratch() {
	if u.scratch != nil {
		uploadBuffers.Put(u.scratch)
		u.scratch = nil
	}
}

func (u *textureUpload) rgba(img image.Image) image.RGBA {
	switch i := img.(type) {
	case *image.RGBA:
		return *i
	case *image.NRGBA:
		// At full alpha, straight and premultiplied pixel bytes coincide.
		if paint.OpaquePixels(i.Pix, i.Stride, i.Rect.Size()) {
			return image.RGBA{Pix: i.Pix, Stride: i.Stride, Rect: i.Rect}
		}
		rgba := u.buffer(i.Rect.Dx(), i.Rect.Dy())
		paint.PremultiplyNRGBA(rgba, i)
		return *rgba
	}
	bounds := img.Bounds()
	rgba := u.buffer(bounds.Dx(), bounds.Dy())
	draw.Draw(rgba, rgba.Rect, img, bounds.Min, draw.Src)
	return *rgba
}

// pixels avoids copying ordinary images and single-row subimages.
// OpenGL's packed upload cannot consume the parent stride of a multi-row SubImage.
func (u *textureUpload) pixels(img *image.RGBA) []byte {
	width, height := img.Rect.Dx(), img.Rect.Dy()
	if width <= 0 || height <= 0 {
		return nil
	}
	rowBytes := width * 4
	if img.Stride == rowBytes || height == 1 {
		return img.Pix[:rowBytes*height]
	}
	pixels := u.buffer(width, height).Pix
	pixelRows{pix: img.Pix, stride: img.Stride}.copyTo(pixels, rowBytes, height)
	return pixels
}

func (p *painter) newGlImageTexture(obj granio.CanvasObject) Texture {
	img, _ := obj.(*canvas.Image)

	width := p.textureScale(img.Size().Width)
	height := p.textureScale(img.Size().Height)

	tex := paint.PaintImage(img, p.canvas, int(width), int(height))
	if tex == nil {
		return noTexture
	}

	return p.imgToTexture(tex, img.ScaleMode)
}

func (p *painter) newGlLinearGradientTexture(obj granio.CanvasObject) Texture {
	gradient, _ := obj.(*canvas.LinearGradient)

	w := gradient.Size().Width
	h := gradient.Size().Height
	switch a := gradient.Angle; {
	case almostEqual(a, geom.AngleQuarter), almostEqual(a, geom.AngleThreeQuarter):
		h = 1
	case almostEqual(a, geom.AngleNone), almostEqual(a, geom.AngleHalf):
		w = 1
	}
	width := p.textureScale(w)
	height := p.textureScale(h)

	return p.imgToTexture(gradient.Generate(int(width), int(height)), canvas.ImageScaleSmooth)
}

func (p *painter) newGlRadialGradientTexture(obj granio.CanvasObject) Texture {
	gradient, _ := obj.(*canvas.RadialGradient)

	width := p.textureScale(gradient.Size().Width)
	height := p.textureScale(gradient.Size().Height)

	return p.imgToTexture(gradient.Generate(int(width), int(height)), canvas.ImageScaleSmooth)
}

type rasterStorage struct {
	width, height int
	filter        canvas.ImageScale
	dirty         bool
}

// InvalidateRaster defers generation until the next visible draw. The normal
// texture cache still owns the GL name and expires hidden rasters via Free.
func (p *painter) InvalidateRaster(r *canvas.Raster) {
	p.materialGeneration++
	if old, ok := p.rasters[r]; ok && !old.dirty {
		old.dirty = true
		p.rasters[r] = old
	}
}

func (p *painter) rasterTexture(r *canvas.Raster) Texture {
	old, known := p.rasters[r]
	cached, ok := cache.GetTexture(r)
	tex := Texture(cached)
	reuse := known && ok && cache.IsValid(cached)
	if reuse && !old.dirty {
		return tex
	}
	size := r.Size()
	img := r.Generator(int(p.textureScale(size.Width)), int(p.textureScale(size.Height)))
	w, h := textureSize(img)
	if w == 0 {
		p.Free(r)
		return noTexture
	}
	// A continuously refreshed raster may be drawn on different scheduler
	// threads. Keep one bounded buffer with its painter until the last raster
	// expires. One-off rasters borrow storage only for the initial upload.
	upload := &p.rasterUpload
	if !reuse {
		if upload.owner == r {
			upload.release()
		}
		upload = &textureUpload{}
		defer upload.release()
	}
	// The generator can return different dimensions from those requested.
	// Redefining a live texture for a large, banded upload can serialize
	// several subsequent subimage writes with earlier draws. Retire that
	// storage at the size transition. Steady frames still use the same name.
	resized := old.width != w || old.height != h
	if reuse && (old.filter != r.ScaleMode || resized && w > maxUploadBuffer/4/h) {
		p.deleteTexture(tex)
		reuse = false
	}
	if reuse {
		p.bindTexture(texture0, tex)
	} else {
		tex = p.newTexture(r.ScaleMode)
		if glDebug {
			count(&p.stats.textures, r, 1)
		}
	}
	var update *canvas.Raster
	if reuse && !resized {
		update = r
	}
	upload.upload(p.ctx, img, w, h, update)
	p.logError()
	if p.rasters == nil {
		p.rasters = make(map[*canvas.Raster]rasterStorage)
	}
	p.rasters[r] = rasterStorage{width: w, height: h, filter: r.ScaleMode}
	// The upload stamp must change even if the driver name stayed the same.
	cache.SetTexture(r, cache.TextureType(tex), p.canvas)
	return tex
}

func (p *painter) newGlTextTexture(obj granio.CanvasObject) Texture {
	text, _ := obj.(*canvas.Text)
	color := text.Color
	if color == nil {
		color = theme.Color(theme.ColorNameForeground)
	}

	bounds := text.MinSize()
	width := int(math.Ceil(float64(p.textureScale(bounds.Width) + paint.VectorPad(text)))) // potentially italic overspill
	height := int(math.Ceil(float64(p.textureScale(bounds.Height) + paint.TextVectorPad))) // space below for descenders / underline
	img := image.NewRGBA(image.Rect(0, 0, width, height))

	face := paint.CachedFontFace(text.TextStyle, text.FontSource, text)
	paint.DrawString(img, text.Text, color, face.Fonts, text.TextSize, p.pixScale, text.TextStyle)
	return p.imgToTexture(img, canvas.ImageScaleSmooth)
}

func (p *painter) clippedTextTexture(text *canvas.Text, visibleOffset, visibleWidth, fullWidth, height int) clippedTextTexture {
	if cached, ok := p.clippedTextTextures[text]; ok {
		if cached.covers(visibleOffset, visibleWidth, height, p.pixScale) {
			cache.GetTexture(text) // Keep the expiry marker alive while this clipped texture is still used.
			return cached
		}
		p.deleteTexture(cached.texture)
	}

	offset, width := textTextureWindow(visibleOffset, visibleWidth, fullWidth, p.maxTextureSize)

	color := text.Color
	if color == nil {
		color = theme.Color(theme.ColorNameForeground)
	}
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	face := paint.CachedFontFace(text.TextStyle, text.FontSource, text)
	paint.DrawStringOffset(img, text.Text, color, face.Fonts, text.TextSize, p.pixScale, text.TextStyle, offset)
	texture := p.imgToTexture(img, canvas.ImageScaleSmooth)

	if p.clippedTextTextures == nil {
		p.clippedTextTextures = make(map[*canvas.Text]clippedTextTexture)
	}
	cached := clippedTextTexture{texture: texture, offset: offset, width: width, height: height, scale: p.pixScale}
	p.clippedTextTextures[text] = cached
	cache.SetTexture(text, cache.NoTexture, p.canvas)
	return cached
}

func (p *painter) freeClippedTextTexture(text *canvas.Text) {
	cached, ok := p.clippedTextTextures[text]
	if !ok {
		return
	}
	p.deleteTexture(cached.texture)
	delete(p.clippedTextTextures, text)
}

func (p *painter) newTexture(textureFilter canvas.ImageScale) Texture {
	if int(textureFilter) >= len(textureFilterToGL) {
		granio.LogError(fmt.Sprintf("Invalid canvas.ImageScale value (%d), using canvas.ImageScaleSmooth as default value", textureFilter), nil)
		textureFilter = canvas.ImageScaleSmooth
	}

	texture := p.ctx.CreateTexture()
	p.logError()
	p.bindTexture(texture0, texture)
	p.logError()
	p.ctx.TexParameteri(texture2D, textureMinFilter, textureFilterToGL[textureFilter])
	p.ctx.TexParameteri(texture2D, textureMagFilter, textureFilterToGL[textureFilter])
	p.ctx.TexParameteri(texture2D, textureWrapS, clampToEdge)
	p.ctx.TexParameteri(texture2D, textureWrapT, clampToEdge)
	p.logError()

	return texture
}

func (p *painter) textureScale(v float32) float32 {
	if p.pixScale == 1.0 {
		return float32(math.Round(float64(v)))
	}

	return float32(math.Round(float64(v * p.pixScale)))
}

func almostEqual(a, b float64) bool {
	return math.Abs(a-b) < floatEqualityThreshold
}
