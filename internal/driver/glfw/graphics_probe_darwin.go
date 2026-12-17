//go:build granio_gpu_test && !no_glfw && !ci && !mobile && !ios && !test_web_driver

package glfw

/*
#cgo LDFLAGS: -framework OpenGL
#define GL_SILENCE_DEPRECATION
#include <OpenGL/OpenGL.h>
*/
import "C"

import "fmt"

// Считываем атрибут текущего виртуального экрана окна, а не произвольного
// устройства из списка адаптеров. Вызов допустим только внутри RunWithContext.
func currentMacGL() (accelerated bool, renderer int, err error) {
	ctx := C.CGLGetCurrentContext()
	if ctx == nil {
		return false, 0, fmt.Errorf("CGLGetCurrentContext: nil")
	}
	format := C.CGLGetPixelFormat(ctx)
	if format == nil {
		return false, 0, fmt.Errorf("CGLGetPixelFormat: nil")
	}
	var screen, hardware, id C.GLint
	if code := C.CGLGetVirtualScreen(ctx, &screen); code != 0 {
		return false, 0, fmt.Errorf("CGLGetVirtualScreen: %d", code)
	}
	if code := C.CGLDescribePixelFormat(format, screen, C.kCGLPFAAccelerated, &hardware); code != 0 {
		return false, 0, fmt.Errorf("CGLDescribePixelFormat: %d", code)
	}
	if code := C.CGLGetParameter(ctx, C.kCGLCPCurrentRendererID, &id); code != 0 {
		return false, 0, fmt.Errorf("CGLGetParameter: %d", code)
	}
	return hardware != 0, int(id), nil
}
