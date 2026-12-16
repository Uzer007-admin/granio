package driver

import "errors"

// RenderMode selects how Granio draws application windows.
type RenderMode uint8

const (
	// RenderAuto uses the platform default and honors GRANIO_RENDERER. On
	// Windows, ordinary opaque widget windows can start on the CPU and
	// acquire a GL context when GPU effects appear. Request RenderOpenGL
	// before Show for a dedicated GL surface from the first frame.
	RenderAuto RenderMode = iota
	// RenderOpenGL uses the platform GL or GLES implementation. Acceleration
	// depends on the graphics driver installed on the device.
	RenderOpenGL
	// RenderSoftware draws the application canvas on the CPU.
	RenderSoftware
)

var (
	// ErrRenderModeUnavailable indicates that the driver cannot use the requested mode.
	ErrRenderModeUnavailable = errors.New("render mode unavailable")
	// ErrRenderModeLocked indicates that the renderer has already been selected.
	ErrRenderModeLocked = errors.New("render mode is already locked")
)

// RenderingDriver is an optional interface implemented by native drivers.
type RenderingDriver interface {
	// SetRenderMode must be called on the main goroutine before NewWindow or Run.
	SetRenderMode(RenderMode) error
	// RenderMode reports the driver default. In Auto use RenderingWindow
	// after Show to check the actual path of a particular window.
	RenderMode() RenderMode
}

// OpenGLPreparer is an optional interface implemented by the Windows driver.
// PrepareOpenGL starts loading the system pixel formats in the background.
// Call before independent application setup if a GPU window is known to be
// needed. It neither creates a context nor changes the selected renderer.
// The channel closes when the attempt finishes, including on failure.
// Do not wait on the UI thread. Show still validates the actual device.
type OpenGLPreparer interface {
	PrepareOpenGL() <-chan struct{}
}

// RenderingWindow is implemented by desktop windows with individual render mode selection.
type RenderingWindow interface {
	// SetRenderMode must be called on the main goroutine before the first Show.
	// RenderAuto uses the driver default.
	SetRenderMode(RenderMode) error
	// RenderMode reports the window's selected drawing path. Call it on the
	// main goroutine. In Auto this may change from software to OpenGL.
	RenderMode() RenderMode
}
