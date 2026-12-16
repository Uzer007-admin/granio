//go:build windows && !arm && !arm64 && !no_glfw && !ci && !mobile && !wasm && !test_web_driver

package glfw

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"os"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/Uzer007-admin/granio/v3"
	"github.com/Uzer007-admin/granio/v3/canvas"
	"github.com/Uzer007-admin/granio/v3/container"
	"github.com/stretchr/testify/require"
)

// Read only our own textures. Honor D3D row padding for non-power-of-two sizes.
func readDXGIFrame(p *wglDXGIPresenter, texture *graphicsCOM) ([]byte, error) {
	desc := graphicsTextureDesc{width: uint32(p.width), height: uint32(p.height), mips: 1, arraySize: 1, format: 28, sampleCount: 1, usage: 3, cpuAccess: 0x20000}
	var staging *graphicsCOM
	r := p.device.call(5, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&staging)))
	if err := graphicsResult("test staging frame", r); err != nil {
		return nil, err
	}
	defer releaseGraphicsCOM(&staging)
	p.immediate.call2(47, uintptr(unsafe.Pointer(staging)), uintptr(unsafe.Pointer(texture)))
	var mapped struct {
		data                 unsafe.Pointer
		rowPitch, depthPitch uint32
	}
	r = p.immediate.call(14, uintptr(unsafe.Pointer(staging)), 0, 1, 0, uintptr(unsafe.Pointer(&mapped)))
	if err := graphicsResult("test map frame", r); err != nil {
		return nil, err
	}
	defer p.immediate.call(15, uintptr(unsafe.Pointer(staging)), 0)
	stride := p.width * 4
	pixels := make([]byte, stride*p.height)
	for y := range p.height {
		row := (*byte)(unsafe.Add(mapped.data, y*int(mapped.rowPitch)))
		copy(pixels[y*stride:], unsafe.Slice(row, stride))
	}
	return pixels, nil
}

func TestWGLDXGIDamageAndRestore(t *testing.T) {
	if os.Getenv("GRANIO_WGL_PRESENT") != "dxgi" {
		t.Skip("run with GRANIO_WGL_PRESENT=dxgi")
	}
	var w *window
	var p *wglDXGIPresenter
	marker := canvas.NewRectangle(color.NRGBA{R: 190, G: 71, B: 31, A: 170})
	label := canvas.NewText("123", color.White)
	var rows [4]*canvas.Text
	var bg *canvas.Raster
	blue := uint8(62)
	runOnMain(func() {
		w = d.CreateWindow("Проверка обновления областей DXGI").(*window)
		w.SetPadded(false)
		marker.CornerRadius = 4
		marker.Resize(granio.NewSize(29, 31))
		marker.Move(granio.NewPos(32, 27))
		label.Resize(granio.NewSize(130, 32))
		label.Move(granio.NewPos(24, 36))
		bg = canvas.NewRasterWithPixels(func(x, y, width, height int) color.Color {
			return color.NRGBA{R: uint8(x % 255), G: uint8(y % 255), B: blue, A: 255}
		})
		objects := []granio.CanvasObject{marker, label}
		for i := range rows {
			rows[i] = canvas.NewText(fmt.Sprint(i), color.White)
			rows[i].Resize(granio.NewSize(80, 21))
			rows[i].Move(granio.NewPos(48, 70+float32(i)*22))
			objects = append(objects, rows[i])
		}
		w.SetContent(container.NewStack(bg, container.NewWithoutLayout(objects...)))
		w.Resize(granio.NewSize(311, 169))
		w.Show()
		p = w.presentation.dxgi
	})
	safe := &safeWindow{window: w}
	defer safe.Close()
	if p == nil && os.Getenv("GRANIO_REQUIRE_DXGI") != "1" {
		t.Skip("WGL/DXGI unavailable")
	}
	require.NotNil(t, p)
	ensureCanvasSize(t, safe, granio.NewSize(311, 169))
	var err error
	var restored, trimmed, retained bool
	runOnMain(func() {
		w.runFrame(func() { w.driver.repaintWindow(w) })
		// The package test app has a separate canvas. Queue refreshes on
		// the native window under test, including an in-place raster change.
		w.canvas.Refresh(marker)
		beforeRepeat := p.frames
		w.runFrame(func() {
			w.driver.repaintWindow(w)
			if !w.presentation.unbound || p.frames != beforeRepeat {
				err = fmt.Errorf("identical frame activated WGL or presented twice")
			}
		})
		if err != nil {
			return
		}
		blue = 147
		w.canvas.Refresh(bg)
		w.runFrame(func() {
			w.driver.repaintWindow(w)
			if w.presentation.unbound || p.frames != beforeRepeat+1 {
				err = fmt.Errorf("raster change: frames %d -> %d, unbound %t", beforeRepeat, p.frames, w.presentation.unbound)
				return
			}
			pixel, readErr := sampleDXGIPixel(p, 4, 4)
			if readErr != nil || pixel.B != blue {
				err = fmt.Errorf("stale raster pixel %v (%v)", pixel, readErr)
				return
			}
			err = compareDamageFrames(w, p, marker, label, rows[:])
		})
		if err != nil {
			return
		}
		w.Hide()
		retained = !w.trimInactivePresentation().IsZero() && p.shared != nil
		w.presentation.trimAt = time.Now().Add(-time.Second)
		w.trimInactivePresentation()
		trimmed = p.shared == nil && p.back == nil && p.object == 0 && !p.frameSubmitted && p.swap != nil
		p.privateInterop = true // exercise the compatibility allocation as well
		before := p.frames
		w.Show()
		restored = p.shared != nil && p.frameSubmitted && p.frames > before && w.presentation.failure == nil
	})
	require.NoError(t, err)
	require.True(t, retained, "a short task switch should keep interop")
	require.True(t, trimmed, "longer inactivity should free interop and retain the swap chain")
	require.True(t, restored, "the first restored frame must be complete")
}

func compareDamageFrames(w *window, p *wglDXGIPresenter, marker *canvas.Rectangle, label *canvas.Text, rows []*canvas.Text) error {
	c := w.canvas
	c.EnsureMinSize()
	c.FreeDirtyTextures()
	updateGLContext(w)
	full := image.Rect(0, 0, p.width, p.height)
	p.damage.Invalidate()
	for step := range 10 {
		switch step {
		case 0, 1:
		case 4:
			// Bulk replacement learns new ink during the full draw.
			label.Text = "456"
			c.Refresh(label)
			for i, row := range rows {
				row.Text = fmt.Sprintf("Строка %d", i)
				c.Refresh(row)
			}
		case 5:
			// The last run should use its new tight bounds immediately.
			last := rows[len(rows)-1]
			last.Text = "тест"
			c.Refresh(last)
		case 6:
			marker.Hide()
		case 7:
			marker.Show()
		default:
			marker.Move(granio.NewPos(20+float32(step)*19, 18+float32(step%4)*10))
		}
		c.FreeDirtyTextures()
		if !w.paintFrame() {
			if step == 1 {
				continue
			}
			return fmt.Errorf("step %d: unexpected empty frame", step)
		}
		r := p.pending
		wantFull := step == 0 || step == 4
		if step == 1 || r.Empty() || !r.In(full) || (r == full) != wantFull {
			return fmt.Errorf("step %d: unexpected damage %v in %v, full only %t", step, r, full, p.fullOnly)
		}
		before := p.frames
		var submitted []byte
		if step == 9 {
			// Inspect the actual back buffer before Present1 and simulate
			// DXGI_ERROR_UNSUPPORTED. The same frame must reach Present.
			var err error
			submitted, err = rejectPartialPresent(w, p)
			if err != nil {
				return err
			}
		} else {
			w.presentFrame()
		}
		if p.frames != before+1 || p.fullOnly != (step == 9) || w.presentation.failure != nil {
			return fmt.Errorf("step %d: DXGI submission failed (%v)", step, w.presentation.failure)
		}
		partial, err := readDXGIFrame(p, p.shared)
		if err != nil {
			return err
		}
		// Redraw the same scene without the retained plan, then restore its
		// history for the next update. Compare every byte, including alpha.
		plan := p.damage
		c.paint(c.Size())
		if err = p.present(p.width, p.height); err != nil {
			return err
		}
		p.damage = plan
		reference, err := readDXGIFrame(p, p.shared)
		if err != nil {
			return err
		}
		if step == 9 {
			if len(submitted) != len(reference) {
				return fmt.Errorf("no back buffer at Present1")
			}
			for y := r.Min.Y; y < r.Max.Y; y++ {
				start := (y*p.width + r.Min.X) * 4
				end := start + r.Dx()*4
				if !bytes.Equal(submitted[start:end], reference[start:end]) {
					return fmt.Errorf("back buffer differs in dirty row %d", y)
				}
			}
		}
		if !bytes.Equal(partial, reference) {
			for i, v := range reference {
				if partial[i] != v {
					return fmt.Errorf("step %d: changed area %v, mismatch at (%d,%d), byte %d vs %d", step, r, i/4%p.width, i/4/p.width, partial[i], v)
				}
			}
		}
	}
	return nil
}

func rejectPartialPresent(w *window, p *wglDXGIPresenter) ([]byte, error) {
	original := p.presentRegionMethod
	var frame []byte
	var err error
	p.presentRegionMethod = syscall.NewCallback(func(_, _, _, _ uintptr) uintptr {
		frame, err = readDXGIFrame(p, p.back)
		return 0x887a0004
	})
	w.presentFrame()
	p.presentRegionMethod = original
	result := frame
	// Windows callbacks are permanent. Do not retain native resources.
	p, frame = nil, nil
	return result, err
}

// A temporary full queue must not be handled as device loss. Test both a
// final static frame and another move arriving before the next UI tick.
func TestWGLDXGIBusyRegion(t *testing.T) {
	if os.Getenv("GRANIO_WGL_PRESENT") != "dxgi" {
		t.Skip("requires DXGI")
	}
	var win *window
	var p *wglDXGIPresenter
	marker := canvas.NewRectangle(color.White)
	marker.Resize(granio.NewSize(16, 16))
	marker.Move(granio.NewPos(20, 25))
	runOnMain(func() {
		win = d.CreateWindow("Обновление фрагмента").(*window)
		win.SetPadded(false)
		win.SetContent(container.NewWithoutLayout(marker))
		win.Resize(granio.NewSize(320, 180))
		win.Show()
		p = win.presentation.dxgi
	})
	defer runOnMain(win.Close)
	if p == nil && os.Getenv("GRANIO_REQUIRE_DXGI") != "1" {
		t.Skip("DXGI unavailable")
	}
	require.NotNil(t, p)
	var err error
	runOnMain(func() {
		paint := func() bool {
			var unbound bool
			win.runFrame(func() { win.driver.repaintWindow(win); unbound = win.presentation.unbound })
			return unbound
		}
		paint()
		var flags uintptr
		busy := syscall.NewCallback(func(_, _, f, _ uintptr) uintptr { flags = f; return 0x887a000a })
		original := p.presentRegionMethod
		for i := range 2 {
			before := p.frames
			flags = 0
			marker.Move(granio.NewPos(52+float32(i)*30, 25))
			p.presentRegionMethod = busy
			paint()
			p.presentRegionMethod = original
			prev := p.queued
			if flags != 8 || prev.Empty() || p.frames != before || !win.canvas.HasDirty() || win.presentation.failure != nil {
				err = fmt.Errorf("busy frame %d: flags %x region %v frames %d -> %d", i, flags, prev, before, p.frames)
				return
			}
			if i == 1 {
				marker.Move(granio.NewPos(138, 25))
			}
			unbound := paint()
			r := p.region.rect
			next := image.Rect(int(r[0]), int(r[1]), int(r[2]), int(r[3]))
			if unbound != (i == 0) || !p.queued.Empty() || p.frames != before+1 || !prev.In(next) || (i == 1 && next == prev) || win.presentation.failure != nil {
				err = fmt.Errorf("retry %d: region %v -> %v, frames %d -> %d, unbound %t", i, prev, next, before, p.frames, unbound)
				return
			}
		}
	})
	require.NoError(t, err)
}

// Compare every pixel of the retained D3D texture against a separate pass
// that rasterizes the same positions from scratch in OpenGL. Finish all
// moves before the reference pass so repeated copies cannot mask trails.
func TestWGLDXGITranslation(t *testing.T) {
	if os.Getenv("GRANIO_WGL_PRESENT") != "dxgi" {
		t.Skip("requires DXGI")
	}
	var w *window
	var p *wglDXGIPresenter
	panel := canvas.NewRectangle(color.NRGBA{R: 32, G: 17, B: 76, A: 255})
	panel.Resize(granio.NewSize(340, 200))
	marker := canvas.NewRectangle(color.NRGBA{R: 205, G: 139, B: 92, A: 180})
	marker.CornerRadius = 7
	marker.Resize(granio.NewSize(29, 25))
	marker.Move(granio.NewPos(65, 60))
	sibling := canvas.NewRectangle(color.White)
	sibling.Resize(granio.NewSize(28, 74))
	sibling.Move(granio.NewPos(135, 45))
	runOnMain(func() {
		w = d.CreateWindow("Проверка перемещения области DXGI").(*window)
		w.SetPadded(false)
		w.SetContent(container.NewWithoutLayout(panel, marker, sibling))
		w.Resize(granio.NewSize(340, 200))
		w.Show()
		p = w.presentation.dxgi
	})
	defer runOnMain(w.Close)
	if p == nil && os.Getenv("GRANIO_REQUIRE_DXGI") != "1" {
		t.Skip("DXGI unavailable")
	}
	require.NotNil(t, p)
	var err error
	var supported bool
	runOnMain(func() { supported = w.canvas.Scale()*w.canvas.texScale == 1 && !p.fullOnly })
	if !supported {
		t.Skip("requires pixel scale 1 and incremental presentation")
	}
	runOnMain(func() {
		steps := []struct {
			x, y       float32
			translated bool
		}{
			{68, 60, true},
			{71, 62, true},
			{68, 58, true},
			{65, 60, true},
			{67.5, 60, false},
			{72, 60, false},
			{93, 60, true},
			{107, 60, false},
			{126, 60, false},
			{92, 60, false},
			{86, 60, true},
			{18, 60, false},
		}

		paint := func() bool {
			var unbound bool
			w.runFrame(func() { w.driver.repaintWindow(w); unbound = w.presentation.unbound })
			return unbound
		}
		paint()
		frames := make([][]byte, len(steps))
		for i, s := range steps {
			marker.Move(granio.NewPos(s.x, s.y))
			before := p.frames
			unbound := paint()
			if !p.queued.Empty() {
				paint()
			}
			if unbound != s.translated || p.frames != before+1 || p != w.presentation.dxgi {
				err = fmt.Errorf("step %d: unbound=%t, want %t; submitted %d", i, unbound, s.translated, p.frames-before)
				return
			}
			frames[i], err = readDXGIFrame(p, p.shared)
			if err != nil {
				return
			}
		}
		w.RunWithContext(func() {
			updateGLContext(w)
			for i, s := range steps {
				marker.Move(granio.NewPos(s.x, s.y))
				w.canvas.paint(w.canvas.Size())
				if err = p.present(p.width, p.height); err != nil {
					return
				}
				var want []byte
				want, err = readDXGIFrame(p, p.shared)
				if err != nil {
					return
				}
				if !bytes.Equal(frames[i], want) {
					for k, v := range want {
						if frames[i][k] != v {
							err = fmt.Errorf("translation %d changed pixel (%d,%d), byte %d vs %d", i, k/4%p.width, k/4/p.width, frames[i][k], v)
							return
						}
					}
				}
			}
		})
	})
	require.NoError(t, err)
}
