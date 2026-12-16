//go:build windows && !wasm && !test_web_driver

package glfw

import (
	"fmt"
	"image"
	"os"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"github.com/Uzer007-admin/glfw/v3.5/glfw"
	"github.com/Uzer007-admin/granio/v3"
	"github.com/Uzer007-admin/granio/v3/driver/desktop"
	"github.com/Uzer007-admin/granio/v3/internal/build"
	"github.com/Uzer007-admin/granio/v3/internal/painter/software"
	"golang.org/x/sys/windows"
)

type windowPresentation struct {
	bind, restore             func()
	unbound                   bool
	minimized                 bool
	nativeES                  bool
	trimAt                    time.Time
	incremental               bool
	deferredGL                bool
	preparing, promoteRasters bool
	staged                    *glfw.Window
	offscreen                 *glfw.Window
	readback                  []byte
	requested                 bool
	automatic                 bool
	dxgi                      *wglDXGIPresenter
	failure                   error
	recoveryAttempted         bool
	checkComposition          bool
	retryAfter                time.Time
	noRedirection             bool
	alphaUnavailable          bool
	acrylicAccent             bool
	acrylicRefresh            acrylicBackdropRefresh
}

func (w *window) preparePresentation() {
	mode := strings.ToLower(strings.TrimSpace(os.Getenv("GRANIO_WGL_PRESENT")))
	w.presentation.requested = !w.software && mode == "dxgi"
	w.presentation.automatic = !w.software && (mode == "" || mode == "auto")
}

func (w *window) opaqueRendering() bool { return w.software }

func (w *window) preparePresentationWindow(alpha, desktopGL bool) {
	if !w.software {
		// 2D painter and blit use only the color attachment.
		glfw.WindowHint(glfw.DepthBits, 0)
		glfw.WindowHint(glfw.StencilBits, 0)
	}
	w.presentation.nativeES = !w.software && !desktopGL && !alpha
	w.presentation.noRedirection = alpha && desktopGL && !w.presentation.alphaUnavailable && (w.presentation.requested || w.presentation.automatic)
	value := glfw.False
	if w.presentation.noRedirection {
		value = glfw.True
	}
	glfw.WindowHint(glfw.Win32NoRedirectionBitmap, value)
}

func (*window) resetPresentationWindowHint() {
	glfw.WindowHint(glfw.Win32NoRedirectionBitmap, glfw.False)
}

func (w *window) retryPresentationWindow(creationFailed bool) bool {
	if !w.presentation.noRedirection || !creationFailed && w.presentation.dxgi != nil && w.presentation.dxgi.composition != nil {
		return false
	}
	w.presentation.alphaUnavailable = true
	w.presentation.noRedirection = false
	return true
}

func (w *window) presentationReady() bool {
	if w.presentation.failure != nil {
		return false
	}
	p := w.presentation.dxgi
	return p == nil || p.frameSubmitted
}

func (w *window) presentationFailure() (uint32, bool) {
	native, _ := w.presentation.failure.(graphicsError)
	return native.code, w.presentation.failure != nil
}

func (w *window) requestPresentationCheck() {
	if p := w.presentation.dxgi; p != nil {
		p.damage.Invalidate()
	}
	if w.presentation.noRedirection {
		w.presentation.checkComposition = true
	}
}

func (w *window) presentationReadyForDamage() bool {
	return w.presentation.dxgi != nil && w.presentation.dxgi.composition == nil
}

func (w *window) canDrawFrame() bool {
	return w.visible && (!w.presentation.minimized || !w.presentationReadyForDamage())
}

func (w *window) setPresentationMinimized(minimized bool) {
	if minimized && w.driver != nil && w.driver.frameContext == w {
		w.driver.releaseFrameContext()
	}
	w.presentation.minimized = minimized
	w.presentation.trimAt = time.Time{}
}

// Keep brief task switches cheap. On a longer absence drop the intermediate
// GPU surface. The two flip buffers still contain the last visible frame on
// restore. The next regular paint recreates interop at the actual size.
func (w *window) trimInactivePresentation() time.Time {
	s := &w.presentation
	p := s.dxgi
	if w.canDrawFrame() || w.viewport == nil || w.closing || p == nil || p.composition != nil || p.shared == nil || s.failure != nil {
		s.trimAt = time.Time{}
		return time.Time{}
	}
	now := time.Now()
	if s.trimAt.IsZero() {
		s.trimAt = now.Add(5 * time.Second)
	}
	if now.Before(s.trimAt) {
		return s.trimAt
	}
	s.trimAt = time.Time{}
	// No deferred renderer changes or callback execution during cleanup.
	target := w.viewport
	if s.offscreen != nil {
		target = s.offscreen
	}
	restore := makeContextCurrent(target)
	defer restore()
	if p.current() {
		p.freeBuffers()
	}
	return time.Time{}
}

// Only regular opaque frames use incremental rendering. First frames,
// captures, explicit repaints, DWM materials and recovery keep the full path.
func (w *window) paintFrame() bool {
	c, s := w.canvas, &w.presentation
	if p := s.dxgi; p != nil {
		p.retryOnly = false
		p.shift = image.Point{}
		if !p.pending.Empty() {
			// A previous repaint was interrupted before presentation.
			p.damage.Invalidate()
			p.pending = image.Rectangle{}
		}
		if s.incremental && p.composition == nil && p.frameSubmitted && !p.fullOnly &&
			!w.visuals.active.Load() && s.failure == nil && build.Mode != granio.BuildDebug &&
			p.width == w.framebuffer.X && p.height == w.framebuffer.Y &&
			p.damage.Begin(c.Painter(), c.Size(), c.texScale, p.width, p.height) {
			c.paintUsing(c.Size(), &p.damage)
			if p.queued.Empty() {
				if r, delta := p.damage.TakeTranslation(); !r.Empty() {
					p.pending, p.shift = r, delta
					return true
				}
			}
			if r, ok := p.damage.Render(); ok {
				p.pending = r
				p.retryOnly = r.Empty() && !p.queued.Empty()
				return !r.Empty() || p.retryOnly
			}
		}
		p.damage.Invalidate()
	}
	w.bindFrameContext()
	updateGLContext(w)
	c.paint(c.Size())
	return true
}

func (w *window) presentationMaxTextureSize() int {
	if p := w.presentation.dxgi; p != nil {
		return p.maxDimension
	}
	return 0
}

func (w *window) initPresentation() {
	s := &w.presentation
	if !s.nativeES && !s.requested && !s.automatic {
		return
	}
	current := glfw.GetCurrentContext()
	if current == nil {
		s.nativeES = false
		return
	}
	api := current.GetAttrib(glfw.ClientAPI)
	s.nativeES = s.nativeES && current == w.viewport && api == glfw.OpenGLESAPI && current.GetAttrib(glfw.ContextCreationAPI) == glfw.NativeContextAPI
	if !s.requested && !s.automatic {
		return
	}
	// ES interop is opt-in. EGL, ES 2 and alpha-reserved windows keep
	// their regular swap even if DXGI was requested.
	if api != glfw.OpenGLAPI && !(s.requested && s.nativeES && current.GetAttrib(glfw.ContextVersionMajor) >= 3) {
		return
	}
	if !glfw.ExtensionSupported("WGL_NV_DX_interop2") {
		return
	}
	hwnd := uintptr(unsafe.Pointer(w.viewport.GetWin32Window()))
	p, err := newWGLDXGIPresenter(hwnd, w.presentation.noRedirection)
	if err != nil {
		if w.presentation.failure != nil {
			granio.LogError("Failed to restore WGL/DXGI presentation", err)
		} else if w.presentation.offscreen != nil {
			granio.LogError("Failed to initialise WGL/DXGI presentation; using offscreen readback", err)
		} else if w.presentation.noRedirection {
			granio.LogError("Failed to initialise DirectComposition; recreating an opaque window", err)
		} else {
			granio.LogError("Failed to initialise WGL/DXGI presentation; using WGL", err)
		}
		return
	}
	w.presentation.dxgi = p
	// A recovered DXGI device no longer needs any fallback readback buffer.
	w.presentation.readback = nil
	w.presentation.failure = nil
}

func (w *window) discardStagedGL() {
	if t := w.presentation.staged; t != nil {
		w.presentation.staged = nil
		t.Destroy()
	}
}

func (w *window) releasePresentation() {
	if w.driver != nil && w.driver.frameContext == w {
		w.driver.releaseFrameContext()
	}
	w.discardStagedGL()
	for i := range waitingDXGI {
		if waitingDXGI[i].w == w {
			// Keep the in-flight marker until its worker returns.
			waitingDXGI[i] = pendingDXGI{}
		}
	}
	w.releaseDXGI()
	if target := w.presentation.offscreen; target != nil {
		target.Destroy()
		w.presentation.offscreen = nil
		w.presentation.readback = nil
	}
}

func (w *window) releaseDXGI() {
	if p := w.presentation.dxgi; p != nil {
		restore := w.activateContext()
		defer restore()
		p.destroy()
		w.presentation.dxgi = nil
	}
}

func (w *window) preparePresentationFirstFrame() {
	if w.visible || w.presentationReady() {
		return
	}
	w.RunWithContext(func() {
		for range 2 {
			w.driver.repaintWindow(w)
			w.presentFrame()
			if w.presentationReady() || w.presentation.failure != nil {
				break
			}
		}
	})
}

var (
	softwareUser32    = windows.NewLazySystemDLL("user32.dll")
	softwareGDI32     = windows.NewLazySystemDLL("gdi32.dll")
	softwareGetDC     = softwareUser32.NewProc("GetDC")
	softwareReleaseDC = softwareUser32.NewProc("ReleaseDC")
	softwareSetDIBits = softwareGDI32.NewProc("SetDIBitsToDevice")
)

type softwareBitmapInfo struct {
	size                             uint32
	width, height                    int32
	planes, bits                     uint16
	compression, imageBytes          uint32
	xPixelsPerMeter, yPixelsPerMeter int32
	colorsUsed, colorsImportant      uint32
}

func presentSoftwareFrame(hwnd uintptr, frame *image.NRGBA) error {
	if frame == nil || frame.Bounds().Empty() {
		return nil
	}
	dc, _, err := softwareGetDC.Call(hwnd)
	if dc == 0 {
		return fmt.Errorf("software renderer GetDC: %w", err)
	}
	defer softwareReleaseDC.Call(hwnd, dc)
	return drawSoftwareFrame(dc, frame)
}

func drawSoftwareFrame(dc uintptr, frame *image.NRGBA) error {
	if frame == nil || frame.Bounds().Empty() {
		return nil
	}
	width, height := frame.Bounds().Dx(), frame.Bounds().Dy()
	if frame.Rect.Min != (image.Point{}) || width > len(frame.Pix)/4 || frame.Stride != width*4 || height > len(frame.Pix)/frame.Stride {
		return fmt.Errorf("software renderer requires a packed frame")
	}
	// Avoid the costly BI_BITFIELDS conversion for non-native channel masks.
	// The UI thread owns this buffer during the synchronous
	// transfer. Restore it for Capture and retries, even when GDI fails.
	pixels := frame.Pix[:frame.Stride*height]
	software.SwapRedBlue(pixels)
	defer software.SwapRedBlue(pixels)
	info := softwareBitmapInfo{
		size: 40, width: int32(width), height: -int32(height), planes: 1,
		bits: 32, imageBytes: uint32(len(pixels)),
	} // top-down BI_RGB
	return drawDIB(dc, pixels, info, width, height)
}

func drawDIB(dc uintptr, pixels []byte, info softwareBitmapInfo, width, height int) error {
	lines, _, err := softwareSetDIBits.Call(dc, 0, 0, uintptr(width), uintptr(height), 0, 0, 0, uintptr(height),
		uintptr(unsafe.Pointer(&pixels[0])), uintptr(unsafe.Pointer(&info)), 0)
	runtime.KeepAlive(pixels)
	if lines == 0 {
		return fmt.Errorf("software renderer SetDIBitsToDevice: %w", err)
	}
	return nil
}

func (w *window) presentFrame() {
	if w.software {
		p := w.canvas.Painter().(*softwareWindowPainter)
		if err := presentSoftwareFrame(uintptr(unsafe.Pointer(w.viewport.GetWin32Window())), p.Frame()); err != nil {
			granio.LogError("Failed to present software frame", err)
		}
		if w.presentation.deferredGL && (p.NeedsGPU() || w.presentation.largeRasterFrame(p)) {
			w.scheduleGL()
		}
		return
	}

	state := &w.presentation
	p := state.dxgi
	if p == nil && state.failure == nil {
		if state.offscreen != nil {
			if err := w.presentOffscreen(); err != nil {
				granio.LogError("Failed to present offscreen GL frame", err)
			}
			return
		}
		w.viewport.SwapBuffers()
		return
	}
	if state.failure != nil && time.Now().Before(state.retryAfter) {
		return
	}
	if w.viewport.GetAttrib(glfw.Iconified) == glfw.True {
		return
	}
	width, height := w.viewport.GetFramebufferSize()
	if width <= 0 || height <= 0 || p != nil && (width > p.maxDimension || height > p.maxDimension) {
		return // Wait for usable geometry before allocating a new frame.
	}
	if state.failure != nil {
		state.recoveryAttempted = false
		w.recoverPresentation(state.failure)
		return
	}
	if state.checkComposition {
		state.checkComposition = false
		if err := p.checkCompositionDevice(); err != nil {
			w.recoverPresentation(err)
			return
		}
	}
	if (!p.pending.Empty() || p.retryOnly) && (p.width != width || p.height != height) {
		// Native size changed between planning and Present. A scissored
		// frame cannot initialize a newly allocated swap chain.
		p.pending = image.Rectangle{}
		p.shift = image.Point{}
		p.damage.Invalidate()
		w.canvas.SetDirty()
		return
	}
	before := p.frames
	if err := p.presentFrame(width, height, state.incremental); err != nil {
		w.recoverPresentation(err)
		return
	}
	if !p.queued.Empty() {
		w.canvas.SetDirty()
		return
	}
	if p.frames != before {
		state.recoveryAttempted = false
		if !state.retryAfter.IsZero() {
			state.retryAfter = time.Time{}
			if w.visuals.active.Load() {
				w.queueVisualApply()
			}
		}
	}
}

func (w *window) recoverPresentation(err error) {
	// Retrying a busy buffer or translating a region may not have bound WGL.
	w.bindFrameContext()
	state := &w.presentation
	state.failure = err
	granio.LogError("Failed to present WGL/DXGI frame", err)
	// Some WGL drivers advertise interop but reject the ES attachment
	// or the first blit. A scissored back buffer cannot be swapped as-is.
	if state.nativeES && (state.recoveryAttempted || state.dxgi == nil || state.dxgi.frames == 0) {
		w.releaseDXGI()
		state.failure, state.recoveryAttempted, state.requested = nil, false, false
		state.retryAfter = time.Time{}
		updateGLContext(w)
		w.canvas.paint(w.canvas.Size())
		w.viewport.SwapBuffers()
		return
	}
	if !state.recoveryAttempted {
		state.recoveryAttempted = true
		if state.dxgi != nil && activeDXGI != nil && state.dxgi.owner == activeDXGI {
			// A second window can still own the old device. Do not select
			// it for this recovery or for newly opened windows.
			activeDXGI = nil
		}
		w.releaseDXGI()
		w.initPresentation()
		if state.dxgi == nil && (state.offscreen != nil || state.nativeES) {
			// Request a complete frame via offscreen readback or a native swap.
			state.failure = nil
			state.recoveryAttempted = false
			state.retryAfter = time.Time{}
			w.canvas.SetDirty()
			return
		}
		if state.dxgi != nil {
			w.canvas.SetDirty()
			return
		}
	}
	// Delay another attempt even if the application keeps requesting frames.
	state.retryAfter = time.Now().Add(time.Second)
	_, status, enabled := w.visualRequest()
	if enabled && status.Phase != desktop.VisualPending {
		status.Phase, status.Reason = desktop.VisualFailed, desktop.VisualNativeFailure
		status.NativeCode, _ = w.presentationFailure()
		status.SurfaceReady = false
		w.publishVisualStatus(status, w.VisualCapabilities())
	}
}
