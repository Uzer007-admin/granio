//go:build windows && (gles || arm || arm64) && !no_glfw && !ci && !mobile && !wasm && !test_web_driver

package glfw

import (
	"image/color"
	"os"
	"syscall"
	"testing"

	"github.com/Uzer007-admin/glfw/v3.5/glfw"
	"github.com/Uzer007-admin/granio/v3"
	"github.com/Uzer007-admin/granio/v3/canvas"
	"github.com/Uzer007-admin/granio/v3/driver/desktop"
	"github.com/stretchr/testify/require"
)

func newESFrameWindow(t *testing.T, alpha bool) *window {
	t.Helper()
	var win *window
	var err error
	var software bool
	runOnMain(func() {
		win = d.CreateWindow("Проверка GLES").(*window)
		if alpha {
			_, err = win.ConfigureVisuals(desktop.VisualOptions{PrepareAlpha: true, Fallback: desktop.VisualFallbackOpaque})
		}
		win.SetPadded(false)
		win.SetContent(canvas.NewRectangle(color.NRGBA{R: 51, G: 122, B: 205, A: 255}))
		win.Resize(granio.NewSize(220, 120))
		win.Show()
		software = win.softwareRendering()
	})
	t.Cleanup(func() { runOnMain(win.Close) })
	require.NoError(t, err)
	if software {
		t.Skip("requires GRANIO_RENDERER=opengl")
	}
	return win
}

func TestGLESFrameContextLifetime(t *testing.T) {
	t.Setenv("GRANIO_WGL_PRESENT", "auto")
	a, b := newESFrameWindow(t, false), newESFrameWindow(t, false)
	var owned, restored, released, external, minimized, unwound, idle bool
	runOnMain(func() {
		d.releaseFrameContext()
		paint := func() { a.runFrame(func() { d.repaintWindow(a) }) }
		func() {
			defer func() {
				unwound = recover() == "test frame" && glfw.GetCurrentContext() == nil && d.frameContext == nil
			}()
			a.runFrame(func() { panic("test frame") })
		}()
		paint()
		d.finishFrameContext()
		owned = d.frameContext == a && glfw.GetCurrentContext() == a.viewport
		paint()
		d.finishFrameContext()
		owned = owned && a.presentation.dxgi == nil && d.frameContext == a && glfw.GetCurrentContext() == a.viewport
		d.finishFrameContext()
		idle = d.frameContext == nil && glfw.GetCurrentContext() == nil
		paint()
		b.RunWithContext(func() {
			paint()
			restored = glfw.GetCurrentContext() == b.viewport
		})
		restored = restored && glfw.GetCurrentContext() == a.viewport
		d.releaseFrameContext()
		released = glfw.GetCurrentContext() == nil && d.frameContext == nil
		b.RunWithContext(func() {
			paint()
			d.releaseFrameContext()
			external = d.frameContext == nil && glfw.GetCurrentContext() == b.viewport
		})
		paint()
		a.setPresentationMinimized(true)
		minimized = d.frameContext == nil && glfw.GetCurrentContext() == nil
		a.setPresentationMinimized(false)
	})
	require.True(t, unwound)
	require.True(t, owned)
	require.True(t, idle)
	require.True(t, restored)
	require.True(t, released)
	require.True(t, external)
	require.True(t, minimized)
}

func TestGLESReservedAlphaUsesNativeSwap(t *testing.T) {
	t.Setenv("GRANIO_WGL_PRESENT", "dxgi")
	w := newESFrameWindow(t, true)
	var native bool
	runOnMain(func() {
		w.runFrame(func() { d.repaintWindow(w) })
		native = w.presentation.dxgi == nil && !w.presentation.nativeES && w.presentation.failure == nil && d.frameContext != w
	})
	require.True(t, native)
}

func TestGLESFailedTransferRestoresNativeSwap(t *testing.T) {
	t.Setenv("GRANIO_WGL_PRESENT", "dxgi")
	w := newESFrameWindow(t, false)
	var p *wglDXGIPresenter
	runOnMain(func() { p = w.presentation.dxgi })
	if p == nil && os.Getenv("GRANIO_REQUIRE_DXGI") != "1" {
		t.Skip("requires native ES 3 with WGL interop")
	}
	require.NotNil(t, p)
	var before color.NRGBA
	var readErr error
	var fallback bool
	runOnMain(func() {
		before, readErr = sampleDXGIPixel(p, 8, 8)
		// Simulate a driver accepting object registration but rejecting the blit.
		p.frames, p.frameSubmitted = 0, false
		p.api.getError = syscall.NewCallback(func() uintptr { return 0x0502 })
		w.RunWithContext(func() { d.repaintWindow(w) })
		w.runFrame(func() { d.repaintWindow(w) })
		fallback = w.presentation.dxgi == nil && w.presentation.failure == nil && !w.presentation.requested &&
			!w.softwareRendering() && p.interop == 0 && p.device == nil
	})
	require.NoError(t, readErr)
	require.Equal(t, color.NRGBA{R: 51, G: 122, B: 205, A: 255}, before)
	require.True(t, fallback)
}
