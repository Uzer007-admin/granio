//go:build !wasm && !test_web_driver

package glfw

import "github.com/Uzer007-admin/glfw/v3.5/glfw"

func (w *window) activateContext() func() {
	target := w.drawingWindow()
	if w.software {
		return func() {}
	}
	return makeContextCurrent(target)
}

func makeContextCurrent(target *glfw.Window) func() {
	previous := glfw.GetCurrentContext()
	if previous == target {
		return func() {}
	}
	target.MakeContextCurrent()
	if previous == nil {
		// The usual outer frame has no previous context. Return the
		// function itself instead of allocating a closure every frame.
		return glfw.DetachCurrentContext
	}
	return previous.MakeContextCurrent
}
