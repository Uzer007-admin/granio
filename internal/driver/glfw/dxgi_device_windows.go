//go:build windows && !wasm && !test_web_driver

package glfw

import (
	"fmt"
	"syscall"
	"unsafe"

	"github.com/Uzer007-admin/glfw/v3.5/glfw"
	"github.com/Uzer007-admin/granio/v3"
	"golang.org/x/sys/windows"
)

// Device ownership, the immediate context, swap chains and WGL interop
// are confined to the UI thread. Only construction of a new, unpublished
// device may run on a worker. No idle device is kept after the last window.
type dxgiDevice struct {
	device, immediate *graphicsCOM
	library           windows.Handle
	limit             int
	users             int
}

var activeDXGI *dxgiDevice

func createDXGIDevice() (_ *dxgiDevice, err error) {
	d := &dxgiDevice{}
	d.library, err = windows.LoadLibraryEx("d3d11.dll", 0, windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			d.destroy()
		}
	}()
	create, err := windows.GetProcAddress(d.library, "D3D11CreateDevice")
	if err != nil {
		return nil, err
	}
	var level uint32
	// D3D_DRIVER_TYPE_HARDWARE, BGRA support for DirectComposition.
	result, _, _ := syscall.SyscallN(create, 0, 1, 0, 0x20, 0, 0, 7, uintptr(unsafe.Pointer(&d.device)), uintptr(unsafe.Pointer(&level)), uintptr(unsafe.Pointer(&d.immediate)))
	if err = graphicsResult("D3D11CreateDevice", result); err != nil {
		return nil, err
	}
	switch {
	case level >= 0xb000:
		d.limit = 16384
	case level >= 0xa000:
		d.limit = 8192
	default:
		return nil, fmt.Errorf("WGL/DXGI requires D3D feature level 10.0 or newer")
	}
	return d, nil
}

func (d *dxgiDevice) destroy() {
	releaseGraphicsCOM(&d.immediate)
	releaseGraphicsCOM(&d.device)
	if d.library != 0 {
		windows.FreeLibrary(d.library)
		d.library = 0
	}
}

func (d *dxgiDevice) release() {
	d.users--
	if d.users != 0 {
		return
	}
	if activeDXGI == d {
		activeDXGI = nil
	}
	d.destroy()
}

// Deferred windows share the device request, but retain independent GL
// drawables. Only the UI thread can adopt or discard a staged drawable.
type pendingDXGI struct {
	w      *window
	target *glfw.Window
}

var waitingDXGI []pendingDXGI

func (w *window) prepareLateDevice(target *glfw.Window) {
	waitingDXGI = append(waitingDXGI, pendingDXGI{w, target})
	if len(waitingDXGI) > 1 {
		return
	}
	go func() {
		prepared, err := createDXGIDevice()
		runOnMain(func() {
			waiting := waitingDXGI
			waitingDXGI = nil
			if err != nil {
				granio.LogError("Failed to prepare D3D11 for deferred OpenGL", err)
			}
			// A foreground request may have installed a device in the meantime.
			if activeDXGI == nil && prepared != nil {
				activeDXGI = prepared
				prepared = nil
				activeDXGI.users++
				defer activeDXGI.release()
			}
			for _, request := range waiting {
				request.finish()
			}
		})
		// Includes shutdown before the completion callback could run.
		if prepared != nil {
			prepared.destroy()
		}
	}()
}

func (request pendingDXGI) finish() {
	w := request.w
	if w == nil || w.presentation.staged != request.target {
		return
	}
	if !w.stillNeedsGL() {
		w.discardStagedGL()
		return
	}
	if activeDXGI == nil {
		w.enableOffscreenGL(offscreenReadback)
	} else {
		w.enableOffscreenGL(offscreenImmediate)
	}
}
