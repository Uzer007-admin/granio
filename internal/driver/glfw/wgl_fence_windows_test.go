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

	"github.com/Uzer007-admin/granio/v3"
	"github.com/Uzer007-admin/granio/v3/canvas"
	"github.com/Uzer007-admin/granio/v3/container"
	"github.com/stretchr/testify/require"
)

func newFencedTestWindow(t *testing.T) (*window, *wglDXGIPresenter, *canvas.Rectangle, *canvas.Text) {
	t.Helper()
	if os.Getenv("GRANIO_WGL_PRESENT") != "dxgi" {
		t.Skip("requires DXGI")
	}
	var win *window
	var p *wglDXGIPresenter
	var active bool
	marker := canvas.NewRectangle(color.NRGBA{R: 201, G: 72, A: 180})
	marker.Resize(granio.NewSize(19, 23))
	marker.Move(granio.NewPos(54, 91))
	marker.CornerRadius = 5
	label := canvas.NewText("Строка 00", color.White)
	label.Resize(granio.NewSize(185, 32))
	label.Move(granio.NewPos(8, 4))
	runOnMain(func() {
		win = d.CreateWindow("Обновление текста и движения DXGI").(*window)
		win.SetPadded(false)
		win.SetContent(container.NewWithoutLayout(label, marker))
		win.Resize(granio.NewSize(320, 180))
		win.Show()
		p = win.presentation.dxgi
		active = p != nil && p.timeline != nil && p.timeline.value >= 2 && p.timeline.value%2 == 0 && p.frameSubmitted
	})
	t.Cleanup(func() { runOnMain(win.Close) })
	if !active && os.Getenv("GRANIO_REQUIRE_FENCE") != "1" {
		t.Skip("requires a shared D3D11 fence and GL Win32 external objects")
	}
	require.True(t, active, "first frame must complete using the GPU timeline")
	return win, p, marker, label
}

func TestWGLDXGIFenceImportFallback(t *testing.T) {
	win, p, _, _ := newFencedTestWindow(t)
	var err error
	var recovered bool
	runOnMain(func() {
		win.RunWithContext(func() {
			prior := p.timeline
			// Make GL reject the handle type. Keep the driver's actual error
			// query in place so pending imports finish before CloseHandle.
			importMemory := p.fenceAPI.importMemory
			rejected := false
			p.fenceAPI.importMemory = syscall.NewCallback(func(memory, size, _, handle uintptr) uintptr {
				rejected = true
				syscall.SyscallN(importMemory, memory, size, 0, handle) // GL_NONE is not a handle type.
				return 0
			})
			p.freeBuffers()
			before := p.frames
			d.repaintWindow(win)
			recovered = rejected && p.fenceAPI == nil && p.timeline == nil && prior.ctx == nil && prior.fence == nil &&
				p.object != 0 && p.frames == before+1 && win.presentation.dxgi == p
			if recovered {
				var frame []byte
				frame, err = readDXGIFrame(p, p.shared)
				if err == nil && bytes.Equal(frame[:4], frame[(100*p.width+62)*4:][:4]) {
					err = fmt.Errorf("missing translucent marker after fallback")
				}
			}
		})
	})
	require.True(t, recovered)
	require.NoError(t, err)
}

// Observe the actual flip buffer before Present. A correct retained texture
// alone cannot catch stale pixels when a flip buffer rotates back into use.
func TestWGLDXGIMovingBuffers(t *testing.T) {
	win, p, marker, label := newFencedTestWindow(t)
	var err error
	var flips, repairs int
	var eligible bool
	runOnMain(func() {
		eligible = win.canvas.Scale()*win.canvas.texScale == 1 && !p.fullOnly
		if !eligible {
			return
		}
		original := p.presentMethod
		probe := p
		busy := false
		p.presentMethod = syscall.NewCallback(func(swap, interval, flags uintptr) uintptr {
			if flags == 8 && busy {
				busy = false
				return 0x887a000a
			}
			if flags == 8 {
				flips++
				if !probe.moves[2].Empty() {
					repairs++
				}
			}
			if err == nil {
				back, readErr := readDXGIFrame(probe, probe.back)
				if readErr != nil {
					err = readErr
				} else {
					reference, readErr := readDXGIFrame(probe, probe.shared)
					if readErr != nil {
						err = readErr
					} else if !bytes.Equal(back, reference) {
						err = fmt.Errorf("stale flip buffer on move %d", flips)
					}
				}
			}
			rc, _, _ := syscall.SyscallN(original, swap, interval, flags)
			return rc
		})
		defer func() { p.presentMethod = original; probe = nil }()
		paint := func() { win.runFrame(func() { d.repaintWindow(win) }) }
		paint()
		for i := 1; i <= 29; i++ {
			if i == 10 || i == 22 {
				label.Text = fmt.Sprintf("Строка %02d", i)
				win.canvas.Refresh(label)
			}
			marker.Move(granio.NewPos(float32(54+i*4), float32(91+i%4)))
			before := p.frames
			inject := i == 7 || i == 19
			busy = inject
			paint()
			if inject && (busy || p.queued != image.Rect(0, 0, p.width, p.height) || p.frames != before || p.lastMove) {
				err = fmt.Errorf("failed to retain a busy full flip at %d", i)
				return
			}
			if !p.queued.Empty() {
				if i == 19 {
					marker.Move(granio.NewPos(136, 93))
				}
				paint()
			}
			if err != nil {
				return
			}
			if p.frames != before+1 || !p.queued.Empty() || win.presentation.dxgi != p || p.timeline == nil {
				err = fmt.Errorf("lost frame at move %d", i)
				return
			}
		}
	})
	if !eligible {
		t.Skip("requires pixel scale 1 and incremental presentation")
	}
	require.NoError(t, err)
	require.Positive(t, flips)
	require.Positive(t, repairs)
}
