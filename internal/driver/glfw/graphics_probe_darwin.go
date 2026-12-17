//go:build granio_gpu_test && !no_glfw && !ci && !mobile && !ios && !test_web_driver

package glfw

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework OpenGL -framework Metal -framework QuartzCore
#define GL_SILENCE_DEPRECATION
#include <OpenGL/OpenGL.h>
#import <AppKit/AppKit.h>
#import <Metal/Metal.h>
#import <QuartzCore/CAMetalLayer.h>

// ANGLE использует слой самого NSView или добавляет в него CAMetalLayer.
static const char *granioMetalSurface(void *view, int *width, int *height) {
    CALayer *root = [(NSView *)view layer];
    CAMetalLayer *metal = nil;
    if ([root isKindOfClass:[CAMetalLayer class]]) {
        metal = (CAMetalLayer *)root;
    } else {
        for (CALayer *layer in root.sublayers) {
            if ([layer isKindOfClass:[CAMetalLayer class]]) {
                metal = (CAMetalLayer *)layer;
                break;
            }
        }
    }
    if (!metal.device)
        return NULL;
    *width = (int)metal.drawableSize.width;
    *height = (int)metal.drawableSize.height;
    return metal.device.name.UTF8String;
}
*/
import "C"

import (
	"fmt"
	"image"
	"unsafe"
)

func currentMetalSurface(view unsafe.Pointer) (string, image.Point) {
	var width, height C.int
	name := C.granioMetalSurface(view, &width, &height)
	return C.GoString(name), image.Pt(int(width), int(height))
}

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
