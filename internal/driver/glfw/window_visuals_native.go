//go:build !wasm && !test_web_driver

package glfw

import (
	"github.com/Uzer007-admin/glfw/v3.5/glfw"
	"github.com/Uzer007-admin/granio/v3/driver/desktop"
	"github.com/Uzer007-admin/granio/v3/internal/painter/gl"
)

// Prepare full frames before Show and on mode changes. Wayland suppresses swaps
// on hidden surfaces: its back buffer is painted here and the first visible swap
// follows a full repaint. PreparedFrames counts prepared draws, not scanouts.
func (w *window) paintVisualFrames() uint32 {
	var prepared uint32
	w.RunWithContext(func() {
		for i := 0; i < 2; i++ {
			w.driver.repaintWindow(w)
			// Leave the last hidden draw in the back buffer. A final swap may
			// acquire an undefined buffer on drivers with more than two buffers.
			// После восстановления устройства новый presenter ещё не имеет
			// готового кадра. Завершаем его скрытую подготовку вторым draw.
			if !w.visible && (i == 0 || !w.presentationReady()) {
				w.presentFrame()
			}
			prepared++
		}
	})
	return prepared
}

func (w *window) resumeDeferredVisuals() {
	v := &w.visuals
	if !v.waitForDrawable || w.closing {
		return
	}
	w.queueVisualApply()
}

func (w *window) queueVisualApply() {
	v := &w.visuals
	v.mu.Lock()
	queue := !v.applyQueued && !v.closed
	if queue {
		v.applyQueued = true
	}
	v.mu.Unlock()
	if queue {
		runOnMainWithWait(w.applyQueuedVisuals, false)
	}
}

func (w *window) applyWindowVisuals() bool {
	options, status, enabled := w.visualRequest()
	if !enabled {
		return true
	}
	if w.viewport == nil || w.closing {
		return false
	}
	width, height := w.viewport.GetFramebufferSize()
	w.visuals.waitForDrawable = width <= 0 || height <= 0 || w.viewport.GetAttrib(glfw.Iconified) == glfw.True
	if w.visuals.waitForDrawable {
		return false
	}
	caps := w.VisualCapabilities()
	caps.SurfaceKnown = true
	caps.Backend = desktop.VisualBackendOpaque
	mode := gl.WindowSurfaceOpaque
	surface := w.probeWindowSurface(options, &caps)
	status.Selected = desktop.BackdropOpaque
	status.Reason, status.NativeAccepted, status.NativeCode = w.applyNativeWindowBackdrop(options, status.RequestID, &caps)
	if status.Reason == desktop.VisualReasonNone && options.Backdrop != desktop.BackdropOpaque {
		mode = gl.WindowSurfaceBackdrop
		status.Selected = options.Backdrop
	}
	status.Backend = caps.Backend
	if options.Backdrop != desktop.BackdropOpaque && status.Reason != desktop.VisualReasonNone {
		status.Phase = desktop.VisualFallback
		if options.Fallback == desktop.VisualFallbackFail {
			status.Phase = desktop.VisualFailed
		}
	} else {
		status.Phase = desktop.VisualReady
	}
	ready := false
	w.RunWithContext(func() {
		if surface != nil {
			ready = surface.SetWindowSurface(mode)
		}
	})
	if !ready && mode == gl.WindowSurfaceBackdrop {
		status.Selected = desktop.BackdropOpaque
		status.Reason = desktop.VisualUnsupportedBackend
		status.Phase = desktop.VisualFallback
		if options.Fallback == desktop.VisualFallbackFail {
			status.Phase = desktop.VisualFailed
		}
		w.RunWithContext(func() {
			if surface != nil {
				ready = surface.SetWindowSurface(gl.WindowSurfaceOpaque)
			}
		})
	}
	return w.finishVisualFrame(options, status, caps, ready)
}

func (w *window) probeWindowSurface(options desktop.VisualOptions, caps *desktop.VisualCapabilities) surfacePainter {
	var surface surfacePainter
	w.RunWithContext(func() {
		surface, _ = w.canvas.Painter().(surfacePainter)
		caps.RendererKnown = true
		caps.RendererBackdrops = 1 << desktop.BackdropOpaque
		if surface != nil {
			caps.AlphaBits = surface.WindowSurfaceAlphaBits()
			probeMode := gl.WindowSurfaceOpaque
			if options.Backdrop != desktop.BackdropOpaque {
				probeMode = gl.WindowSurfaceBackdrop
			}
			if surface.SetWindowSurface(probeMode) {
				if caps.AlphaBits > 0 {
					caps.RendererBackdrops = (1 << (desktop.BackdropSystemBlur + 1)) - 1
				}
			}
		}
	})
	return surface
}

func (w *window) finishVisualFrame(options desktop.VisualOptions, status desktop.VisualStatus, caps desktop.VisualCapabilities, ready bool) bool {
	// On fallback/opaque, publish opaque pixels before disabling redirection
	// alpha. This avoids displaying an old transparent buffer as solid black.
	hidden := w.viewport.GetAttrib(glfw.Visible) == glfw.False
	preparedNow := uint32(0)
	if ready {
		// Wayland blur state is double-buffered. Queue its removal before the
		// opaque swap, so pixels and effect change in the same surface commit.
		if status.Selected == desktop.BackdropOpaque && caps.Backend == desktop.VisualBackendWayland {
			w.clearBackdropForFrame(options, &status)
		}
		preparedNow = w.paintVisualFrames()
		status.PreparedFrames += preparedNow
	}
	status.SurfaceReady = ready && preparedNow > 0 && w.presentationReady()
	status.FirstFrameBeforeShow = status.FirstFrameBeforeShow || hidden && status.SurfaceReady
	if status.Selected == desktop.BackdropOpaque && status.SurfaceReady && caps.Backend != desktop.VisualBackendWayland {
		w.clearBackdropForFrame(options, &status)
	}
	if !status.SurfaceReady {
		status.Phase = desktop.VisualFailed
		status.Reason = desktop.VisualUnsupportedBackend
		if code, failed := w.presentationFailure(); failed {
			status.Reason, status.NativeCode = desktop.VisualNativeFailure, code
		}
	}
	caps.CanChangeWithoutRecreate = caps.AlphaSurface && caps.RendererBackdrops.Supports(desktop.BackdropTransparent)
	w.publishVisualStatus(status, caps)
	return status.SurfaceReady
}

func (w *window) clearBackdropForFrame(options desktop.VisualOptions, status *desktop.VisualStatus) {
	if code, err := w.clearNativeWindowBackdrop(); err != nil {
		status.NativeAccepted = false
		status.NativeCode, status.Reason = code, desktop.VisualNativeFailure
		status.Phase = desktop.VisualFallback
		if options.Fallback == desktop.VisualFallbackFail || options.Backdrop == desktop.BackdropOpaque {
			status.Phase = desktop.VisualFailed
		}
	}
}

func (w *window) prepareVisualFirstFrame() bool { return w.applyWindowVisuals() }
