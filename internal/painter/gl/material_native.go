//go:build !android && !ios && !mobile && !wasm && !test_web_driver

package gl

import (
	"math"
	"strings"
	"time"

	"github.com/Uzer007-admin/gl/capabilities"
	capnative "github.com/Uzer007-admin/gl/capabilities/native"
	"github.com/Uzer007-admin/gl/material"
	es "github.com/Uzer007-admin/gl/v2.0/gles2"
	core "github.com/Uzer007-admin/gl/v2.1/material"
	"github.com/Uzer007-admin/glfw/v3.5/glfw"
	"github.com/Uzer007-admin/granio/v3"
	"github.com/Uzer007-admin/granio/v3/canvas"
	"github.com/Uzer007-admin/granio/v3/internal"
	paint "github.com/Uzer007-admin/granio/v3/internal/painter"
	"github.com/Uzer007-admin/granio/v3/theme"
)

const (
	softwareCaptureBytes = 1600000
	softwareDownsample   = 8
	coordinateBits       = 32
	expandChannel        = 257
	glBlend              = 0x0BE2
)

const (
	materialTextureBudget  = 48 << 20
	captureTextureBudget   = 16 << 20
	softwareMaterialBudget = 2 << 20
	liveSurfaceBit         = 1 << 63
	trackedSurfaceBit      = 1 << 62
	backdropSurfaceBit     = 1 << 61
	channelBits            = 16
)

type nativeMaterialPipeline struct {
	ctx           context
	es            bool
	software      bool
	mask          programState
	device        *material.GLDevice
	renderer      *material.Renderer
	source        material.Target
	slot          int
	keys          [material.MaxLayers]material.Key
	owners        [material.MaxLayers]*canvas.Material
	valid         [material.MaxLayers]bool
	quality       [material.MaxLayers]uint8
	serial        uint64
	ownerSerial   [material.MaxLayers]uint64
	frame         uint64
	captureLimit  uint64
	captures      uint64
	snapshot      materialSnapshotKey
	regions       [material.MaxLayers][4]int
	budget        paint.SoftwareBlurBudget
	priorityDrawn bool
}

type materialSnapshotKey struct {
	owner            *canvas.Material
	region           [4]int
	surface, content uint64
	pxScale          float32
}

func newMaterialPipeline(p *painter) materialPipeline {
	context, err := capnative.Query(glfw.GetProcAddress)
	if err != nil {
		return nil
	}
	var api material.DrawProcedures
	if context.API == capabilities.OpenGLES {
		api, err = es.LoadWithProcAddrFunc(glfw.GetProcAddress)
	} else {
		api, err = core.LoadWithProcAddrFunc(glfw.GetProcAddress)
	}
	if err != nil {
		return nil
	}
	device, err := material.NewGLDevice(context, api)
	if err != nil {
		return nil
	}
	// 16 MiB is reserved for the GPU-only lower-layer capture, including its
	// transactional resize. Pool texels and capture together never exceed 64 MiB.
	software := softwareGLRenderer(context.Renderer)
	poolLimit, captureLimit := uint64(materialTextureBudget), uint64(captureTextureBudget)
	if software {
		captureLimit = softwareCaptureBytes
		poolLimit = softwareMaterialBudget - captureLimit
	}
	renderer, err := material.NewRenderer(context, api, poolLimit)
	if err != nil {
		return nil
	}
	return &nativeMaterialPipeline{
		ctx: p.ctx, es: context.API == capabilities.OpenGLES, software: software,
		device: device, renderer: renderer, captureLimit: captureLimit,
	}
}

func softwareGLRenderer(renderer string) bool {
	renderer = strings.ToLower(renderer)
	return strings.Contains(renderer, "llvmpipe") || strings.Contains(renderer, "softpipe") ||
		strings.Contains(renderer, "swiftshader") || strings.Contains(renderer, "gdi generic") ||
		strings.Contains(renderer, "software rasterizer") || strings.Contains(renderer, "apple software renderer")
}

func (n *nativeMaterialPipeline) ResetFrame() {
	n.slot = 0
	n.priorityDrawn = false
	n.frame++
	n.budget.ResetFrame()
}

func (n *nativeMaterialPipeline) Close() {
	if n.mask.ref != noProgram {
		n.ctx.DeleteProgram(n.mask.ref)
		n.ctx.DeleteBuffer(n.mask.buff)
	}
	n.renderer.Close()
	if n.source.Texture != 0 {
		n.device.DeleteTarget(n.source.Handle)
	}
	n.source = material.Target{}
}

func captureTargetBytes(width, height int) uint64 {
	if width <= 0 || height <= 0 {
		return 0
	}
	if width > math.MaxInt32 || height > math.MaxInt32 {
		return math.MaxUint64
	}
	return uint64(width) * uint64(height) * 4
}

func (n *nativeMaterialPipeline) Statistics() map[string]uint64 {
	s := n.renderer.Stats()
	source := captureTargetBytes(n.source.Width, n.source.Height)
	return map[string]uint64{"pool_bytes": s.UsedBytes, "capture_bytes": source, "captures": n.captures, "cache_hits": s.CacheHits, "target_allocations": s.TargetAllocations, "budget_bytes": s.BudgetBytes + n.captureLimit}
}

func (n *nativeMaterialPipeline) Draw(p *painter, m *canvas.Material, pos granio.Position, frame granio.Size, clip *internal.ClipItem) bool {
	if n.software && !m.SoftwareBlur {
		return false
	}
	if !n.ensureMask(p) {
		return false
	}
	x, y := int(math.Round(float64(pos.X*p.pixScale))), int(math.Round(float64(pos.Y*p.pixScale)))
	w, h := int(math.Round(float64(m.Size().Width*p.pixScale))), int(math.Round(float64(m.Size().Height*p.pixScale)))
	fw := int(math.Round(float64(frame.Width * p.pixScale)))
	if !n.validRegion(x, y, w, h, fw, p.fbHeight) {
		return false
	}
	quality := m.Downsample
	var started time.Time
	if n.software {
		started = time.Now()
		quality = n.budget.Begin(m, w, h, softwareDownsample, started)
		if quality == 0 {
			return false
		}
		defer func() { n.budget.End(time.Since(started)) }()
	}
	slot, ok := n.reserveSlot(m.Priority)
	if !ok {
		return false
	}
	p.FlushGlyphs()
	if !n.ensureCapture(p, w, h) {
		return false
	}
	if quality == 0 {
		quality = 2
	}
	bg := theme.Color(theme.ColorNameBackground)
	r, g, b, a := bg.RGBA()
	key := material.Key{
		Surface: uint64(fw&math.MaxInt32)<<coordinateBits | uint64(p.fbHeight&math.MaxInt32),
		Content: p.materialGeneration, Style: uint64(x&math.MaxInt32)<<coordinateBits | uint64(y&math.MaxInt32),
		ScaleX: p.pixScale, ScaleY: p.pixScale, Radius: m.BlurRadius, Noise: m.Noise,
		Tint:   [4]float32{float32(m.Tint.R) / 0xff, float32(m.Tint.G) / 0xff, float32(m.Tint.B) / 0xff, float32(m.Tint.A) / 0xff},
		Linear: m.Linear,
	}
	if m.Live {
		key.Content = n.frame
		key.Surface ^= liveSurfaceBit
	} else if m.TrackBackdrop {
		key.Content = m.BackdropRevision()
		key.Surface ^= trackedSurfaceBit
	}
	if p.windowSurface == WindowSurfaceBackdrop {
		key.Surface ^= backdropSurfaceBit
		t := p.windowBackdropTint
		r, g, b, a = uint32(t.R)*expandChannel, uint32(t.G)*expandChannel, uint32(t.B)*expandChannel, uint32(t.A)*expandChannel
	}
	key.Content ^= uint64(r)<<(3*channelBits) | uint64(g)<<(2*channelBits) | uint64(b)<<channelBits | uint64(a)
	if n.owners[slot] != m {
		n.serial++
		n.owners[slot] = m
		n.ownerSerial[slot] = n.serial
		n.valid[slot] = false
	}
	key.Surface ^= n.ownerSerial[slot]
	region := [4]int{x, y, w, h}
	if !n.valid[slot] || n.keys[slot] != key || n.quality[slot] != quality || n.regions[slot] != region {
		snapshot := materialSnapshotKey{m, region, key.Surface, key.Content, p.pixScale}
		if n.snapshot != snapshot {
			capture := n.source
			capture.Width, capture.Height = w, h
			n.snapshot = materialSnapshotKey{}
			p.bindings.resetTextures()
			if err := n.device.CopySnapshot(capture, x, p.fbHeight-y-h); err != nil {
				return false
			}
			n.snapshot = snapshot
			n.captures++
		}
	}
	result, err := n.renderer.Render(slot, n.source, material.Region{Width: w, Height: h}, quality, key)
	if err != nil || result.Rendered {
		// A GPU pass owns the program, vertex input and blend/scissor state.
		p.bindings.reset()
		p.scissorEnabled, p.scissorKnown = false, false
		p.ctx.Enable(glBlend)
		if clip != nil {
			p.StartClipping(clip.Rect())
		} else {
			p.ctx.Disable(scissorTest)
		}
	}
	if err != nil {
		n.valid[slot] = false
		return false
	}
	n.keys[slot], n.valid[slot], n.quality[slot], n.regions[slot] = key, true, quality, region
	points, _, _ := p.rectCoords(m.Size(), pos, frame, canvas.ImageFillStretch, 1, 0)
	for i := 3; i < len(points); i += 4 {
		points[i] = 1 - points[i]
	} // framebuffer textures have a bottom-left origin
	mask := n.mask
	corners := m.EffectiveCornerRadii()
	p.useProgram(mask.ref)
	p.updateBuffer(mask.buff, points[:])
	p.UpdateVertexArray(mask, attrVertex, 2, 4, 0)
	p.UpdateVertexArray(mask, attrVertexTextureCoordinates, 2, 4, 2)
	p.SetUniform2f(mask, "extent", float32(w), float32(h))
	p.SetUniform4f(mask, "radii", corners.TopLeft*p.pixScale, corners.TopRight*p.pixScale,
		corners.BottomRight*p.pixScale, corners.BottomLeft*p.pixScale)
	if p.windowSurface == WindowSurfaceBackdrop {
		p.SetUniform1f(mask, "pass", 0)
		p.blendFunc(zero, oneMinusSrcAlpha)
		p.ctx.DrawArrays(triangleStrip, 0, 4)
		p.blendFunc(one, one)
	} else {
		p.blendFunc(one, oneMinusSrcAlpha)
	}
	p.SetUniform1f(mask, "pass", 1)
	p.bindTexture(texture0, Texture(result.Target.Texture))
	p.ctx.DrawArrays(triangleStrip, 0, 4)
	if n.software {
		m.SetEffect(canvas.MaterialSoftwareBlur)
	} else {
		m.SetEffect(canvas.MaterialHardwareBlur)
	}
	return true
}

func (n *nativeMaterialPipeline) validRegion(x, y, w, h, fw, fh int) bool {
	if w <= 0 || h <= 0 || x < 0 || y < 0 || fw < w || fh < h || fw > math.MaxInt32 || fh > math.MaxInt32 || x > fw-w || y > fh-h || w > n.device.MaxTextureSize() || h > n.device.MaxTextureSize() {
		return false
	}
	if captureTargetBytes(w, h) > n.captureLimit {
		return false
	}
	return true
}

func (n *nativeMaterialPipeline) reserveSlot(priority bool) (int, bool) {
	slot := material.MaxLayers - 1 - n.slot
	if priority {
		if n.priorityDrawn {
			return 0, false
		}
		slot = 0
		n.priorityDrawn = true
	} else {
		if slot < 0 || slot == 0 && n.priorityDrawn {
			return 0, false
		}
		n.slot++
	}
	return slot, true
}

func (n *nativeMaterialPipeline) ensureCapture(p *painter, w, h int) bool {
	if n.source.Width < w || n.source.Height < h {
		// Target creation and snapshot copies bind textures outside the painter.
		p.bindings.resetTextures()
		width, height := max(w, n.source.Width), max(h, n.source.Height)
		bytes := captureTargetBytes(width, height)
		oldBytes := captureTargetBytes(n.source.Width, n.source.Height)
		if bytes > n.captureLimit || oldBytes > n.captureLimit-bytes {
			if !n.software {
				return false
			}
			width, height = w, h
			n.device.DeleteTarget(n.source.Handle)
			n.source = material.Target{}
			n.snapshot = materialSnapshotKey{}
			n.valid = [material.MaxLayers]bool{}
		}
		handle, err := n.device.CreateTarget(width, height)
		if err != nil {
			return false
		}
		if n.source.Texture != 0 {
			n.device.DeleteTarget(n.source.Handle)
		}
		n.source = material.Target{Handle: handle, Width: width, Height: height}
		n.valid = [material.MaxLayers]bool{}
		n.snapshot = materialSnapshotKey{}
	}
	return true
}
