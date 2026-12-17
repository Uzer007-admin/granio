//go:build granio_gpu_test && !no_glfw && !ci && !mobile && !ios && !test_web_driver

package glfw

import (
	"image"
	"image/color"
	"strings"
	"testing"
	"time"

	"github.com/Uzer007-admin/gl/capabilities"
	capnative "github.com/Uzer007-admin/gl/capabilities/native"
	"github.com/Uzer007-admin/glfw/v3.5/glfw"
	"github.com/Uzer007-admin/granio/v3"
	"github.com/Uzer007-admin/granio/v3/canvas"
	"github.com/Uzer007-admin/granio/v3/container"
	"github.com/stretchr/testify/require"
)

// Проверяем именно задний буфер окна перед SwapBuffers. Снимок Canvas
// использует отдельный FBO и сам по себе не проверяет вывод в окно.
func TestMacGraphics(t *testing.T) {
	w := createWindowWithResizeCallback("Granio OpenGL")
	defer w.Close()
	w.SetPadded(false)
	bg := canvas.NewRectangle(color.NRGBA{R: 255, A: 255})
	w.SetContent(bg)
	w.Resize(granio.NewSize(320, 200))
	runOnMain(w.Show)

	var accelerated bool
	var previous image.Point
	for i, size := range []granio.Size{granio.NewSize(320, 200), granio.NewSize(416, 256)} {
		want := color.NRGBA{R: 255, A: 255}
		if i != 0 {
			want = color.NRGBA{G: 255, A: 255}
			runOnMain(func() {
				bg.FillColor = want
				bg.Refresh()
				w.window.Resize(size)
			})
		}
		var pixels image.Point
		require.Eventually(t, func() bool {
			ready := false
			runOnMain(func() {
				pixels.X, pixels.Y = w.viewport.GetFramebufferSize()
				x, y := w.canvas.PixelCoordinateForPosition(granio.NewPos(size.Width, size.Height))
				ready = w.canvas.Size() == size && pixels == image.Pt(x, y) && x > 0 && y > 0
			})
			return ready
		}, 5*time.Second, 20*time.Millisecond)
		require.Greater(t, pixels.X, previous.X)
		require.Greater(t, pixels.Y, previous.Y)
		previous = pixels

		var frame image.Image
		var ctx capabilities.Context
		var id int
		var device string
		var drawable image.Point
		var egl bool
		var hw bool
		var err error
		runOnMain(func() {
			w.RunWithContext(func() {
				ctx, err = capnative.Query(glfw.GetProcAddress)
				if err != nil {
					return
				}
				egl = w.viewport.GetAttrib(glfw.ContextCreationAPI) == glfw.EGLContextAPI
				if !egl {
					hw, id, err = currentMacGL()
					if err != nil {
						return
					}
				}
				w.canvas.FreeDirtyTextures()
				w.paintFrame()
				frame = w.canvas.Painter().(backBufferCapturer).CaptureBack(w.canvas)
				w.presentFrame()
				if egl {
					device, drawable = currentMetalSurface(w.viewport.GetCocoaView())
				}
			})
		})
		require.NoError(t, err)
		require.NotEmpty(t, ctx.Renderer)
		require.Equal(t, useAngleMetal, egl)
		if egl {
			t.Logf("GL_RENDERER=%q GL_VERSION=%q CAMetalLayer=%q drawable=%v framebuffer=%v", ctx.Renderer, ctx.Version, device, drawable, pixels)
			require.Equal(t, capabilities.OpenGLES, ctx.API)
			require.Contains(t, ctx.Renderer, "ANGLE Metal Renderer")
			require.NotEmpty(t, device)
			require.Contains(t, ctx.Renderer, device)
			require.Equal(t, pixels, drawable)
			hw = true
		} else {
			t.Logf("GL_RENDERER=%q GL_VERSION=%q CGLRendererID=%#x CGLAccelerated=%t framebuffer=%v", ctx.Renderer, ctx.Version, id, hw, pixels)
		}
		if strings.Contains(strings.ToLower(ctx.Renderer), "software") {
			require.False(t, hw, "GL_RENDERER disagrees with the active surface")
		}
		if i > 0 {
			require.Equal(t, accelerated, hw)
		}
		accelerated = hw
		require.NotNil(t, frame)
		require.Equal(t, image.Rectangle{Max: pixels}, frame.Bounds())
		for _, point := range []image.Point{image.Pt(4, 4), pixels.Div(2), pixels.Sub(image.Pt(5, 5))} {
			require.Equal(t, want, color.NRGBAModel.Convert(frame.At(point.X, point.Y)), "pixel %v", point)
		}
	}

	// При выключенном SoftwareBlur программный GL обязан показать резервный цвет.
	m := canvas.NewMaterial(color.NRGBA{B: 255, A: 255})
	m.Tint = color.NRGBA{}
	w.SetContent(container.NewStack(bg, m))
	frame, err := w.glCanvasCaptureForTest()
	require.NoError(t, err)
	center := frame.Bounds().Max.Div(2)
	pixel := color.NRGBAModel.Convert(frame.At(center.X, center.Y))
	if accelerated {
		require.Equal(t, canvas.MaterialHardwareBlur, m.Effect())
		require.Equal(t, color.NRGBA{G: 255, A: 255}, pixel)
		if useAngleMetal {
			t.Log("GRANIO_GLES=metal")
		} else {
			t.Log("GRANIO_OPENGL=hardware")
		}
	} else {
		require.Equal(t, canvas.MaterialOpaque, m.Effect())
		require.Equal(t, color.NRGBA{B: 255, A: 255}, pixel)
		t.Log("GRANIO_OPENGL=software")
	}
}
