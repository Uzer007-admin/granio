//go:build !windows && !wasm && !test_web_driver

package glfw

import "github.com/Uzer007-admin/glfw/v3.5/glfw"

func (w *window) drawingWindow() *glfw.Window { return w.viewport }
