//go:build !wasm && !test_web_driver

package glfw

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/Uzer007-admin/granio/v3"
	"github.com/Uzer007-admin/granio/v3/internal/build"

	"github.com/Uzer007-admin/glfw/v3.5/glfw"
)

const idleEventWait = 250 * time.Millisecond

var (
	loopWaiting       atomic.Bool
	nativeEventMu     sync.RWMutex
	nativeEventsReady bool
)

func wakeMainLoop() {
	if !loopWaiting.Load() {
		return
	}
	nativeEventMu.RLock()
	if nativeEventsReady {
		glfw.PostEmptyEvent()
	}
	nativeEventMu.RUnlock()
}

func sampleMonitorFrameRate() int {
	maximum := defaultFrameRate
	for _, monitor := range glfw.GetMonitors() {
		if mode := monitor.GetVideoMode(); mode != nil && mode.RefreshRate > maximum {
			maximum = mode.RefreshRate
		}
	}
	return maximum
}

// Never detach a context supplied by the caller or another window.
func (d *gLDriver) releaseFrameContext() {
	if win := d.frameContext; win != nil {
		d.frameContext = nil
		d.frameContextUsed = false
		if win.viewport != nil && glfw.GetCurrentContext() == win.viewport {
			glfw.DetachCurrentContext()
		}
	}
}

// Pointer motion can arrive between ticks, after the last dirty flag was
// cleared. Keep the binding until a tick goes by without a draw by its owner.
// The normal idle timeout bounds retention without another timer or wakeup.
func (d *gLDriver) finishFrameContext() {
	if d.frameContext == nil {
		return
	}
	if !d.frameContextUsed || !d.frameContext.visible || d.frameContext.closing {
		d.releaseFrameContext()
		return
	}
	d.frameContextUsed = false
}

func (d *gLDriver) runLoop() {
	var nextFrame time.Time
	var previousInterval time.Duration
	for {
		select {
		case <-d.done:
			d.finishLoop()
			return
		default:
		}
		// Keep native input responsive even under a long queue of UI callbacks.
		d.pollEvents()
		drainMainQueue(nextFrame)
		nextVisualUpdate := d.processWindowEvents()
		now := time.Now()
		d.updateMonitorFrameRate(sampleMonitorFrameRate)
		interval := time.Second / time.Duration(d.FrameRate())
		if interval != previousInterval {
			nextFrame = now
			previousInterval = interval
		}
		if !now.Before(nextFrame) {
			d.prepareAnimationVisibility()
			d.animation.TickAnimations()
			d.drawSingleFrame()
			d.finishFrameContext()
			// Keep the cadence anchored instead of accumulating every wake's
			// scheduling delay. Skip missed periods without burst catch-up.
			if nextFrame.IsZero() {
				nextFrame = now
			}
			completed := time.Now()
			nextFrame = nextFrame.Add((completed.Sub(nextFrame)/interval + 1) * interval)
		}

		// Arm before checking work: publishing a queue item or setting dirty
		// after this point posts an event, so the native wait cannot lose a wake.
		loopWaiting.Store(true)
		select {
		case <-d.done:
			loopWaiting.Store(false)
			d.finishLoop()
			return
		case f := <-funcQueue.Out():
			loopWaiting.Store(false)
			executeMainFunc(f)
			continue
		default:
		}
		wait := idleEventWait
		if d.hasFrameWork() {
			wait = time.Until(nextFrame)
		}
		if !nextVisualUpdate.IsZero() {
			wait = min(wait, time.Until(nextVisualUpdate))
		}
		if wait > 0 {
			glfw.WaitEventsTimeout(wait.Seconds())
		}
		loopWaiting.Store(false)
	}
}

// platform values returned by forcePlatform to override GLFW's auto-detection.
const (
	platformAuto    = ""
	platformX11     = "x11"
	platformWayland = "wayland"
)

func (d *gLDriver) initGLFW() {
	if useAngleMetal {
		glfw.InitHint(glfw.AnglePlatformType, glfw.AnglePlatformTypeMetal)
	}
	switch forcePlatform() {
	case platformX11:
		glfw.InitHint(glfw.PlatformHint, int(glfw.PlatformX11))
	case platformWayland:
		glfw.InitHint(glfw.PlatformHint, int(glfw.PlatformWayland))
	default:
		glfw.InitHint(glfw.PlatformHint, int(glfw.AnyPlatform))
	}
	err := glfw.Init()
	if err != nil {
		granio.LogError("failed to initialise GLFW", err)
		return
	}

	d.displayPlatform.Store(int64(glfw.GetPlatform()))
	glfw.SetMonitorConfigurationCallback(func() { d.monitorFrameRateDirty.Store(true) })
	d.monitorFrameRateDirty.Store(true)
	initCursors()
	nativeEventMu.Lock()
	nativeEventsReady = true
	nativeEventMu.Unlock()
	build.IsWayland = glfw.GetPlatform() == glfw.PlatformWayland
}

func (*gLDriver) pollEvents() {
	glfw.PollEvents() // This call blocks while window is being resized, which prevents freeDirtyTextures from being called
}

func (d *gLDriver) Terminate() {
	// Quit can reach Terminate before the event loop destroys closing windows.
	// Interop resources must be released with their WGL context still alive.
	for _, win := range d.windows {
		win.(*window).releasePresentation()
	}
	nativeEventMu.Lock()
	nativeEventsReady = false
	glfw.SetMonitorConfigurationCallback(nil)
	glfw.Terminate()
	nativeEventMu.Unlock()
}
