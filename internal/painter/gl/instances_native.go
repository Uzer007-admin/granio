//go:build !android && !ios && !mobile && !wasm && !test_web_driver && cgo

package gl

/*
#include <stdint.h>
#if defined(_WIN32) && !defined(_WIN64)
#define GRANIO_GL_CALL __stdcall
#else
#define GRANIO_GL_CALL
#endif
typedef void (GRANIO_GL_CALL *GranioDivisor)(unsigned int, unsigned int);
typedef void (GRANIO_GL_CALL *GranioDrawInstances)(unsigned int, int, int, int);

// Keep the three transient divisors local to this draw. The same indices
// may name ordinary vertex attributes in the very next shader.
static void granioDrawQuads(uintptr_t divisor, uintptr_t draw, unsigned int rect,
                            unsigned int uv, unsigned int color, int count) {
    GranioDivisor set = (GranioDivisor)divisor;
    set(rect, 1);
    set(uv, 1);
    set(color, 1);
    ((GranioDrawInstances)draw)(0x0005, 0, 4, count); // GL_TRIANGLE_STRIP
    set(rect, 0);
    set(uv, 0);
    set(color, 0);
}
*/
import "C"

import (
	"strings"

	"github.com/Uzer007-admin/gl/capabilities"
	"github.com/Uzer007-admin/glfw/v3.5/glfw"
)

// Optional entry points belong to the current context. Never use a pointer
// from another window or require them when loading the GL 2.1 / ES 2 API.
func (p *painter) prepareInstances(version string) {
	api, major, minor, err := capabilities.ParseVersion(version)
	supported := api == capabilities.OpenGL && (major > 3 || major == 3 && minor >= 3) ||
		api == capabilities.OpenGLES && major >= 3
	if err != nil || !supported {
		return
	}
	divisor := uintptr(glfw.GetProcAddress("glVertexAttribDivisor"))
	draw := uintptr(glfw.GetProcAddress("glDrawArraysInstanced"))
	if divisor <= 3 || draw <= 3 || divisor == ^uintptr(0) || draw == ^uintptr(0) {
		return
	}
	p.initInstances = func() {
		src := strings.Replace(string(shaderVertGlyph), "\n", "\n#define GRANIO_INSTANCED 1\n", 1)
		ref, err := p.createProgram([]byte(src), shaderFragGlyph)
		if err != nil {
			return // The regular six-vertex path remains available.
		}
		state := programState{ref: ref, buff: p.createBuffer(0), uniforms: make(map[string]*uniformState), attributes: make(map[string]Attribute)}
		rect := p.attribLocation(state, "vertRect")
		uv := p.attribLocation(state, attrVertexTextureCoordinates)
		color := p.attribLocation(state, attrVertexColor)
		p.programs.linked[builtinGlyph] = state
		p.drawInstances = func(n int) {
			C.granioDrawQuads(C.uintptr_t(divisor), C.uintptr_t(draw), C.uint(rect), C.uint(uv), C.uint(color), C.int(n))
		}
	}
}
