//go:build windows && !wasm && !test_web_driver

package glfw

import (
	"fmt"
	"os"
	"strings"
	"unsafe"

	"github.com/Uzer007-admin/glfw/v3.5/glfw"
	"github.com/Uzer007-admin/granio/v3"
	"github.com/Uzer007-admin/granio/v3/canvas"
	"github.com/Uzer007-admin/granio/v3/driver"
	"github.com/Uzer007-admin/granio/v3/internal/driver/common"
	"github.com/Uzer007-admin/granio/v3/internal/painter/gl"
	"github.com/Uzer007-admin/granio/v3/internal/painter/software"
)

// Opaque widget trees can avoid loading two graphics drivers for a list,
// form or dialog. A dedicated drawing surface, explicit presentation mode
// or a requested window effect always keeps the normal GL creation path.
func (w *window) selectAutoRenderer(desktopGL bool) {
	if w.software || !w.driver.renderAutomatic || w.renderMode != driver.RenderAuto ||
		w.visuals.active.Load() || w.FullScreen() {
		return
	}
	if mode := strings.TrimSpace(os.Getenv("GRANIO_WGL_PRESENT")); mode != "" && !strings.EqualFold(mode, "auto") {
		return
	}
	width, height := w.screenSize(w.canvas.Size())
	// One full HD opaque buffer is just under 8 MiB. Prefer GPU rendering
	// for larger initial surfaces and custom graphics.
	if width > 0 && height > (8<<20)/4/width {
		return
	}
	features := w.sceneFeatures(true)
	if features.widgets && !features.graphics && (!features.raster || desktopGL) {
		w.software = true
		w.presentation.deferredGL = true
		w.presentation.promoteRasters = desktopGL
	}
}

// A small decorative raster in a form must not load two GPU drivers.
// Count generated pixels, not logical bounds: scale, clipping and later
// resizes are reflected in the next frame without walking the scene.
const autoRasterPixels = 256 * 256

func (s *windowPresentation) largeRasterFrame(p *softwareWindowPainter) bool {
	return s.promoteRasters && p.RasterPixels() > autoRasterPixels
}

type sceneFeatures struct{ widgets, graphics, raster bool }

func (w *window) sceneFeatures(initial bool) (features sceneFeatures) {
	w.canvas.WalkTrees(func(node *common.RenderCacheNode, _ granio.Position) {
		if features.graphics {
			return
		}
		switch obj := node.Obj().(type) {
		case *canvas.Shader:
			features.graphics = true
		case *canvas.Material:
			features.graphics = !obj.CanPaintTint() && obj.EffectsAllowed()
		case *canvas.Blur:
			// A temporary modal popup also uses Blur. Its CPU implementation
			// can draw it without paying for a new GL context on a click.
			features.graphics = initial && obj.Radius > 0
		case *canvas.Raster:
			features.raster = true
		case granio.Widget:
			features.widgets = true
		}
	}, nil)
	return
}

// A GLFW_NO_API window cannot acquire a GLFW context in place. If a widget
// later needs a GPU material or shader, use an invisible GL drawable. DXGI
// still presents directly to the original HWND. Input, IME, accessibility
// and native handles never move. Never swap the invisible window.
func (w *window) drawingWindow() *glfw.Window {
	s := &w.presentation
	if !s.deferredGL && s.offscreen == nil {
		return w.viewport
	}
	if !w.closing && w.viewport != nil && w.framebuffer.X > 0 && w.framebuffer.Y > 0 {
		if s.deferredGL && w.sceneFeatures(false).graphics {
			// A direct RunWithContext must expose a real context immediately,
			// even if a background upgrade has not finished yet.
			w.enableOffscreenGL(offscreenImmediate)
		}
		if target := s.offscreen; target != nil {
			if x, y := target.GetFramebufferSize(); x != w.framebuffer.X || y != w.framebuffer.Y {
				target.SetSize(w.framebuffer.X, w.framebuffer.Y)
			}
		}
	}
	if s.offscreen != nil {
		return s.offscreen
	}
	return w.viewport
}

func (w *window) newDrawingWindow() (*glfw.Window, error) {
	glfw.WindowHint(glfw.Visible, glfw.False)
	glfw.WindowHint(glfw.Decorated, glfw.False)
	glfw.WindowHint(glfw.Floating, glfw.False)
	glfw.WindowHint(glfw.TransparentFramebuffer, glfw.False)
	glfw.WindowHint(glfw.DepthBits, 0)
	glfw.WindowHint(glfw.StencilBits, 0)
	initWindowHints()
	target, err := glfw.CreateWindow(w.framebuffer.X, w.framebuffer.Y, "", nil, nil)
	if err != nil || target == nil {
		if target != nil {
			target.Destroy()
		}
		if err == nil {
			err = errOpenGLRendererInit
		}
		return nil, err
	}
	return target, nil
}

func (w *window) stillNeedsGL() bool {
	if w.isClosing() || !w.visible || !w.presentation.deferredGL ||
		w.framebuffer.X <= 0 || w.framebuffer.Y <= 0 {
		return false
	}
	features := w.sceneFeatures(false)
	return features.graphics || features.raster && w.presentation.largeRasterFrame(w.canvas.Painter().(*softwareWindowPainter))
}

type offscreenMode uint8

const (
	offscreenImmediate offscreenMode = iota // direct request or a ready D3D device
	offscreenDeferred                       // stage a drawable while its device loads
	offscreenReadback                       // device creation failed
)

// For a raster, stage the hidden drawable and keep showing CPU frames while
// D3D11 loads. No intermediate GL readback and no second full-window upload.
func (w *window) enableOffscreenGL(mode offscreenMode) {
	s := &w.presentation
	target := s.staged
	s.staged = nil
	s.deferredGL = false // avoid repeated initialization on failure
	if target == nil {
		var err error
		target, err = w.newDrawingWindow()
		if err != nil {
			granio.LogError("Cannot create deferred GL surface", err)
			return
		}
	} else if x, y := target.GetFramebufferSize(); x != w.framebuffer.X || y != w.framebuffer.Y {
		target.SetSize(w.framebuffer.X, w.framebuffer.Y)
	}
	defer func() {
		if s.offscreen == nil && s.staged == nil {
			target.Destroy()
		}
	}()
	restore := makeContextCurrent(target)
	defer restore()
	if glfw.GetCurrentContext() != target {
		granio.LogError("Cannot activate deferred GL context", errOpenGLRendererInit)
		return
	}
	if mode == offscreenDeferred && activeDXGI == nil && target.GetAttrib(glfw.ClientAPI) == glfw.OpenGLAPI && glfw.ExtensionSupported("WGL_NV_DX_interop2") {
		s.staged, s.deferredGL = target, true
		w.prepareLateDevice(target)
		return
	}
	p := gl.NewPainter(w.canvas, w)
	p.Init()
	if p.MaxTextureSize() <= 0 {
		granio.LogError("Cannot initialize deferred OpenGL", errOpenGLRendererInit)
		return
	}
	cpu, _ := w.canvas.Painter().(*softwareWindowPainter)
	s.offscreen = target
	s.automatic = true
	w.software = false
	w.canvas.SetPainter(p)
	if mode != offscreenReadback {
		w.initPresentation()
	}
	if s.dxgi == nil && cpu != nil && cpu.Frame() != nil {
		// Only the compatibility path needs a buffer for GL readback.
		s.readback = cpu.Frame().Pix
	}
	w.driver.renderFallback = false
	w.canvas.SetDirty()
}

// Without WGL_NV_DX_interop2 only a late switch needs readback. A normal
// OpenGL window uses its own back buffer. Keep one bounded scratch slice
// and hand GL's bottom-up rows directly to the positive-height DIB.
func (w *window) presentOffscreen() error {
	width, height := w.viewport.GetFramebufferSize()
	if width <= 0 || height <= 0 || w.viewport.GetAttrib(glfw.Iconified) != glfw.False {
		return nil
	}
	if x, y := w.presentation.offscreen.GetFramebufferSize(); x != width || y != height {
		return fmt.Errorf("offscreen surface size mismatch")
	}
	if width > (256<<20)/4/height {
		return fmt.Errorf("offscreen surface exceeds readback budget")
	}
	size := width * height * 4
	pixels := w.presentation.readback
	// Release a superseded large surface after a substantial downsize.
	if cap(pixels) < size || cap(pixels) > 4<<20 && size < cap(pixels)/4 {
		pixels = make([]byte, size)
	}
	pixels = pixels[:size]
	w.presentation.readback = pixels
	reader, ok := w.canvas.Painter().(interface{ ReadBackRGBA(int, int, []byte) error })
	if !ok {
		return errOpenGLRendererInit
	}
	if err := reader.ReadBackRGBA(width, height, pixels); err != nil {
		return err
	}
	software.SwapRedBlue(pixels)
	hwnd := uintptr(unsafe.Pointer(w.viewport.GetWin32Window()))
	dc, _, err := softwareGetDC.Call(hwnd)
	if dc == 0 {
		return fmt.Errorf("offscreen GetDC: %w", err)
	}
	defer softwareReleaseDC.Call(hwnd, dc)
	info := softwareBitmapInfo{size: 40, width: int32(width), height: int32(height), planes: 1, bits: 32, imageBytes: uint32(size)}
	return drawDIB(dc, pixels, info, width, height)
}
