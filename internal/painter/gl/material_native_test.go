//go:build !android && !ios && !mobile && !wasm && !test_web_driver

package gl

import "testing"

func TestSoftwareGLRenderer(t *testing.T) {
	for name, software := range map[string]bool{
		"Apple Software Renderer": true,
		"APPLE SOFTWARE RENDERER": true,
		"Apple M2":                false,
		"Apple M4 Pro (Metal)":    false,
		"ANGLE (Apple, ANGLE Metal Renderer: Apple M1, Unspecified Version)": false,
		"llvmpipe (LLVM 21.1.1, 256 bits)":                                   true,
		"ANGLE (Google, Vulkan SwiftShader)":                                 true,
		"AMD Radeon Pro 5500M OpenGL Engine":                                 false,
	} {
		if got := softwareGLRenderer(name); got != software {
			t.Errorf("softwareGLRenderer(%q) = %v, want %v", name, got, software)
		}
	}
}
