//go:build (((gles || arm || arm64) && !darwin) || (darwin && granio_angle)) && !wasm && !test_web_driver

package glfw

import (
	"runtime"

	"github.com/Uzer007-admin/glfw/v3.5/glfw"
)

const useAngleMetal = runtime.GOOS == "darwin"

func initWindowHints() bool {
	if useAngleMetal {
		glfw.WindowHint(glfw.ContextCreationAPI, glfw.EGLContextAPI)
	}
	glfw.WindowHint(glfw.ClientAPI, glfw.OpenGLESAPI)
	glfw.WindowHint(glfw.ContextVersionMajor, 2)
	glfw.WindowHint(glfw.ContextVersionMinor, 0)
	return false
}
