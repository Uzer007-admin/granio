//go:build windows && !wasm && !test_web_driver

package glfw

import (
	"runtime"
	"sync"
	"unsafe"

	"github.com/Uzer007-admin/glfw/v3.5/glfw"
	"github.com/Uzer007-admin/granio/v3/internal/painter/gl"
)

// The first query may load the vendor ICD and take substantially longer
// than SetPixelFormat itself. Touch only a common screen DC on a worker.
// GLFW, the HWND, context and the final format choice stay on the UI thread.
var systemGL = struct {
	once  sync.Once
	ready chan struct{}
}{ready: make(chan struct{})}

func (*gLDriver) PrepareOpenGL() <-chan struct{} {
	startOpenGLPreparation()
	return systemGL.ready
}

func startOpenGLPreparation() {
	systemGL.once.Do(func() {
		go func() {
			defer close(systemGL.ready)
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			dc, _, _ := softwareGetDC.Call(0)
			if dc == 0 {
				return
			}
			defer softwareReleaseDC.Call(0, dc)
			var pfd [40]byte // PIXELFORMATDESCRIPTOR
			softwareGDI32.NewProc("DescribePixelFormat").Call(dc, 1, uintptr(len(pfd)), uintptr(unsafe.Pointer(&pfd[0])))
		}()
	})
}

// During a normal software frame the painter sees every visible object.
// Avoid an extra scene walk on every caret blink or scroll event. Explicit
// RunWithContext and capture keep their synchronous context semantics.
func (w *window) runFrame(f func()) {
	s := &w.presentation
	if w.software && s.deferredGL {
		f()
		return
	}
	if s.nativeES && w.driver.frameContext == nil {
		// A failed first frame must not leak a new binding to the caller.
		defer func() {
			if failure := recover(); failure != nil {
				if w.driver.frameContext == w {
					w.driver.releaseFrameContext()
				}
				panic(failure)
			}
		}()
	}
	if !w.presentationReadyForDamage() || s.failure != nil || s.dxgi.fullOnly ||
		w.visuals.active.Load() || s.incremental || w.isClosing() {
		if s.nativeES && !s.incremental && !w.isClosing() {
			w.retainESContext()
		}
		w.RunWithContext(f)
		return
	}
	// Making even an unused WGL context current and releasing it can submit
	// work to the driver. Bind on the first texture operation or actual draw.
	if s.bind == nil {
		s.bind = w.bindFrameContext
	}
	s.incremental, s.unbound = true, true
	defer func() {
		s.incremental, s.unbound = false, false
		if s.restore != nil {
			restore := s.restore
			s.restore = nil
			restore()
		}
	}()
	gl.WithDeferredContext(w.canvas.Painter(), s.bind, f)
}

func (w *window) bindFrameContext() {
	s := &w.presentation
	if s.unbound {
		s.unbound = false
		if s.nativeES {
			w.retainESContext()
		}
		s.restore = w.activateContext()
	}
}

// Windows may flush on each context switch. Keep one opaque ES context
// during an active run of frames. The first idle tick releases it.
// Never borrow ownership from a nested callback or an external caller.
func (w *window) retainESContext() {
	if !w.visible || w.presentation.minimized || w.visuals.active.Load() {
		return
	}
	if w.driver.frameContext == w {
		w.driver.frameContextUsed = true
		return
	}
	if w.driver.frameContext != nil || glfw.GetCurrentContext() != nil {
		return
	}
	w.viewport.MakeContextCurrent()
	w.driver.frameContext = w
	w.driver.frameContextUsed = true
}

func (w *window) scheduleGL() {
	s := &w.presentation
	if s.preparing || s.staged != nil || !s.deferredGL || w.isClosing() {
		return
	}
	s.preparing = true
	original := w.viewport
	ready := w.driver.PrepareOpenGL()
	// Queue even when formats are warm to avoid creating a second window
	// from inside the first Show or while submitting a GDI frame.
	go func() {
		<-ready
		runOnMainWithWait(func() {
			if w.viewport != original {
				return
			}
			s.preparing = false
			if w.stillNeedsGL() {
				w.enableOffscreenGL(offscreenDeferred)
			}
		}, false)
	}()
}
