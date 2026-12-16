//go:build windows && !gles && !arm && !arm64 && !no_glfw && !ci && !mobile && !wasm && !test_web_driver

package glfw

import (
	"image/color"
	"os"
	"testing"
	"time"

	"github.com/Uzer007-admin/glfw/v3.5/glfw"
	"github.com/Uzer007-admin/granio/v3"
	"github.com/Uzer007-admin/granio/v3/canvas"
	"github.com/Uzer007-admin/granio/v3/container"
	"github.com/Uzer007-admin/granio/v3/driver"
	"github.com/Uzer007-admin/granio/v3/driver/desktop"
	"github.com/Uzer007-admin/granio/v3/widget"
	"github.com/stretchr/testify/require"
)

func TestWindowsAutoRasterPreview(t *testing.T) {
	if !d.renderAutomatic {
		t.Skip("requires Auto")
	}
	t.Setenv("GRANIO_WGL_PRESENT", "auto")
	var w *window
	var view *glfw.Window
	var mode driver.RenderMode
	var preview color.NRGBA
	var earlyClose *window
	var lightweight bool
	runOnMain(func() {
		makeRaster := func(size granio.Size) *window {
			win := d.CreateWindow("Растровое окно").(*window)
			win.SetPadded(false)
			r := canvas.NewRasterWithPixels(func(x, y, width, height int) color.Color { return color.NRGBA{G: 157, A: 255} })
			win.SetContent(container.NewStack(widget.NewLabel("Проверка"), r))
			win.Resize(size)
			win.Show()
			return win
		}
		large := granio.NewSize(380, 260)
		w = makeRaster(granio.NewSize(190, 130))
		view = w.viewport
		if p, ok := w.canvas.Painter().(*softwareWindowPainter); ok {
			lightweight = p.RasterPixels() > 0 && p.RasterPixels() <= autoRasterPixels &&
				!w.presentation.preparing && w.presentation.staged == nil && w.presentation.offscreen == nil
		}
		earlyClose = makeRaster(large)
		earlyClose.Close()
		mode = w.RenderMode()
		if p, ok := w.canvas.Painter().(*softwareWindowPainter); ok && p.Frame() != nil {
			preview = p.Frame().NRGBAAt(30, 40)
		}
		w.Resize(large)
	})
	defer runOnMain(func() { w.Close() })
	require.True(t, lightweight)
	require.Equal(t, driver.RenderSoftware, mode)
	require.Equal(t, color.NRGBA{G: 157, A: 255}, preview)
	var pixel color.NRGBA
	var err error
	needsDXGI := os.Getenv("GRANIO_REQUIRE_DXGI") == "1"
	var retained int
	require.Eventually(t, func() bool {
		done := false
		runOnMain(func() {
			if w.RenderMode() != driver.RenderOpenGL || w.viewport != view || earlyClose.viewport != nil {
				return
			}
			if needsDXGI {
				p := w.presentation.dxgi
				if p == nil || !p.frameSubmitted {
					return
				}
				retained = cap(w.presentation.readback)
				pixel, err = sampleDXGIPixel(p, 30, 40)
			} else {
				img, e := w.canvas.CaptureWithError()
				err = e
				if e == nil {
					pixel = color.NRGBAModel.Convert(img.At(30, 40)).(color.NRGBA)
				}
			}
			done = true
		})
		return done
	}, 6*time.Second, 10*time.Millisecond)
	require.NoError(t, err)
	require.Equal(t, preview, pixel)
	require.Zero(t, retained, "DXGI must release the temporary GDI frame")
}

func TestWindowsAutoStagedSurfaceLifecycle(t *testing.T) {
	if !d.renderAutomatic {
		t.Skip("requires Auto")
	}
	t.Setenv("GRANIO_WGL_PRESENT", "auto")
	var w *window
	var stale, resized, disposed, preserved, fallback bool
	var err error
	runOnMain(func() {
		w = d.CreateWindow("Проверка отложенной поверхности").(*window)
		w.SetPadded(false)
		w.SetContent(widget.NewLabel("Проверка"))
		w.Resize(granio.NewSize(340, 260))
		w.Show()
		defer w.Close()
		view := w.viewport
		first, e := w.newDrawingWindow()
		if e != nil {
			err = e
			return
		}
		w.presentation.staged = first
		// The graphic was removed before the worker returned.
		pendingDXGI{w, first}.finish()
		disposed = w.software && w.presentation.staged == nil && w.presentation.deferredGL
		second, e := w.newDrawingWindow()
		if e != nil {
			err = e
			return
		}
		w.presentation.staged = second
		pendingDXGI{w, first}.finish()
		stale = w.presentation.staged == second
		w.Resize(granio.NewSize(394, 272))
		raster := canvas.NewRasterWithPixels(func(x, y, width, height int) color.Color { return color.White })
		w.SetContent(container.NewStack(widget.NewLabel("Проверка"), raster))
		w.runFrame(func() { w.driver.repaintWindow(w) })
		w.enableOffscreenGL(offscreenReadback)
		preserved = w.viewport == view && !w.software && w.presentation.offscreen == second
		x, y := second.GetFramebufferSize()
		resized = x == w.framebuffer.X && y == w.framebuffer.Y
		w.RunWithContext(func() {
			w.driver.repaintWindow(w)
			fallback = w.presentation.dxgi == nil && len(w.presentation.readback) == x*y*4 && w.presentation.readback[0] == 255
		})
	})
	require.NoError(t, err)
	require.True(t, stale && disposed, "stale worker must neither promote nor destroy a new surface")
	require.True(t, resized && preserved, "adoption must retain the HWND at the new size")
	require.True(t, fallback, "the readback path must work without D3D11")
}

func TestWindowsAutoSharesDeviceAcrossWindows(t *testing.T) {
	t.Setenv("GRANIO_WGL_PRESENT", "dxgi")
	var first, second *window
	var a, b *wglDXGIPresenter
	var same bool
	runOnMain(func() {
		create := func(c color.Color) *window {
			w := d.CreateWindow("Общее устройство").(*window)
			w.SetPadded(false)
			w.SetContent(canvas.NewRectangle(c))
			w.Resize(granio.NewSize(180, 120))
			w.Show()
			return w
		}
		first, second = create(color.White), create(color.Black)
		a, b = first.presentation.dxgi, second.presentation.dxgi
		if a != nil && b != nil {
			same = a.owner != nil && a.owner == b.owner && a.swap != b.swap && a.shared != b.shared
		}
	})
	defer runOnMain(func() { first.Close(); second.Close() })
	if (a == nil || b == nil) && os.Getenv("GRANIO_REQUIRE_DXGI") != "1" {
		t.Skip("DXGI unavailable")
	}
	require.True(t, same)
	runOnMain(func() { first.Close() })
	require.Eventually(t, func() bool {
		done := false
		runOnMain(func() { done = first.viewport == nil && a.device == nil && b.device != nil })
		return done
	}, time.Second, 10*time.Millisecond)
	var pixel color.NRGBA
	var err error
	runOnMain(func() {
		second.RunWithContext(func() {
			d.repaintWindow(second)
			pixel, err = sampleDXGIPixel(b, 20, 20)
		})
	})
	require.NoError(t, err)
	require.Equal(t, color.NRGBA{A: 255}, pixel)
}

func TestWindowsAutoSelection(t *testing.T) {
	t.Setenv("GRANIO_WGL_PRESENT", "auto")
	t.Setenv("GRANIO_RENDERER", "auto")
	var choseLight, largeGL, materialGL, shaderGL, hiddenLight, pinnedGL, configuredGL, forcedGL, keptFallback bool
	runOnMain(func() {
		instance := &gLDriver{}
		instance.lockRenderMode()
		choose := func(content granio.CanvasObject, mode driver.RenderMode, size granio.Size, configured bool) bool {
			w := &window{canvas: newCanvas(), driver: instance, renderMode: mode}
			w.canvas.context = w
			w.canvas.SetContent(content)
			w.canvas.Resize(size)
			w.visuals.active.Store(configured)
			w.selectRenderer()
			w.selectAutoRenderer(true)
			return w.software && w.presentation.deferredGL
		}
		label := func() *widget.Label { return widget.NewLabel("Список") }
		size := granio.NewSize(800, 600)
		choseLight = choose(label(), driver.RenderAuto, size, false)
		keptFallback = instance.renderFallback
		largeGL = !choose(label(), driver.RenderAuto, granio.NewSize(2560, 1440), false)
		materialGL = !choose(container.NewStack(label(), canvas.NewMaterial(color.White)), driver.RenderAuto, size, false)
		shaderGL = !choose(container.NewStack(label(), canvas.NewShader("one", nil, nil)), driver.RenderAuto, size, false)
		hidden := canvas.NewShader("two", nil, nil)
		hidden.Hide()
		hiddenLight = choose(container.NewStack(label(), hidden), driver.RenderAuto, size, false)
		pinnedGL = !choose(label(), driver.RenderOpenGL, size, false)
		configuredGL = !choose(label(), driver.RenderAuto, size, true)
		instance.renderAutomatic = false
		forcedGL = !choose(label(), driver.RenderAuto, size, false)
	})
	require.True(t, choseLight)
	require.True(t, keptFallback)
	require.True(t, largeGL)
	require.True(t, materialGL)
	require.True(t, shaderGL)
	require.True(t, hiddenLight)
	require.True(t, pinnedGL)
	require.True(t, configuredGL)
	require.True(t, forcedGL)
}

func TestWindowsAutoLateShader(t *testing.T) {
	if !d.renderAutomatic {
		t.Skip("run with GRANIO_RENDERER=auto")
	}
	t.Setenv("GRANIO_WGL_PRESENT", "auto")
	var w *window
	var original *glfw.Window
	var mode driver.RenderMode
	var api int
	var first color.Color
	var err error
	var restored, same, hidden, hasDXGI bool
	var before *glfw.Window
	shader := canvas.NewShader("autoLate", []byte("#version 110\nvoid main(){gl_FragColor=vec4(0.,1.,0.,1.);}"), nil)
	shader.Hide()
	runOnMain(func() {
		before = glfw.GetCurrentContext()
		w = d.CreateWindow("Проверка Auto").(*window)
		w.SetPadded(false)
		w.SetContent(container.NewStack(widget.NewLabel("Начало"), canvas.NewRectangle(color.NRGBA{B: 255, A: 255}), shader))
		w.Resize(granio.NewSize(280, 160))
		w.Show()
		original = w.viewport
		mode, api = w.RenderMode(), w.viewport.GetAttrib(glfw.ClientAPI)
		img, e := w.canvas.CaptureWithError()
		err = e
		if e == nil {
			first = img.At(40, 40)
		}
	})
	defer runOnMain(func() { w.Close() })
	require.NoError(t, err)
	require.Equal(t, driver.RenderSoftware, mode)
	require.Equal(t, glfw.NoAPI, api)
	require.Equal(t, color.NRGBA{B: 255, A: 255}, color.NRGBAModel.Convert(first))
	// The native alpha format is decided once, even if the drawing path changes.
	_, err = w.ConfigureVisuals(desktop.VisualOptions{PrepareAlpha: true})
	require.ErrorIs(t, err, desktop.ErrVisualNeedsRecreate)
	err = nil

	for _, size := range []granio.Size{granio.NewSize(280, 160), granio.NewSize(391, 233)} {
		var captured color.Color
		var shared color.NRGBA
		var submitted bool
		runOnMain(func() {
			shader.Show()
			w.Resize(size)
			w.RunWithContext(func() {
				d.repaintWindow(w)
				target := w.presentation.offscreen
				hidden = target != nil && target.GetAttrib(glfw.Visible) == glfw.False && glfw.GetCurrentContext() == target
				if p := w.presentation.dxgi; p != nil {
					hasDXGI = true
					submitted = p.frameSubmitted && p.width == w.framebuffer.X && p.height == w.framebuffer.Y
					shared, err = sampleDXGIPixel(p, 40, 40)
					if err != nil {
						return
					}
				}
				// Exercise the non-interop fallback even on a DXGI driver.
				if hidden {
					if err = w.presentOffscreen(); err != nil {
						return
					}
				}
				img, e := w.canvas.CaptureWithError()
				err = e
				if e == nil {
					captured = img.At(40, 40)
				}
			})
			restored, same = glfw.GetCurrentContext() == before, original == w.viewport
			mode = w.RenderMode()
		})
		require.NoError(t, err)
		require.True(t, same && hidden && restored)
		require.Equal(t, driver.RenderOpenGL, mode)
		require.Equal(t, color.NRGBA{G: 255, A: 255}, color.NRGBAModel.Convert(captured))
		if hasDXGI || os.Getenv("GRANIO_REQUIRE_DXGI") == "1" {
			require.True(t, submitted)
			require.Equal(t, color.NRGBA{G: 255, A: 255}, shared)
		}
	}
	var late error
	runOnMain(func() {
		shader.Hide()
		w.RunWithContext(func() { d.repaintWindow(w) })
		mode = w.RenderMode()
		_, late = w.ConfigureVisuals(desktop.VisualOptions{Backdrop: desktop.BackdropTransparent, Fallback: desktop.VisualFallbackOpaque})
	})
	require.Equal(t, driver.RenderOpenGL, mode)
	require.ErrorIs(t, late, desktop.ErrVisualNeedsRecreate)
}
