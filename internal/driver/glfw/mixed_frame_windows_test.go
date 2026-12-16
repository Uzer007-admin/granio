//go:build windows && !no_glfw && !ci && !mobile && !wasm && !test_web_driver

package glfw

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/Uzer007-admin/glfw/v3.5/glfw"
	"github.com/Uzer007-admin/granio/v3"
	"github.com/Uzer007-admin/granio/v3/canvas"
	"github.com/Uzer007-admin/granio/v3/container"
)

// Run with GRANIO_RENDERER=opengl, FYNE_SCALE=1 and -benchtime=1x -count=3.
// A mixed iteration measures 753 updates through return from Present or SwapBuffers.
// The move interval, warmup frames and setup are excluded from the percentiles.
// Report the tail and the maximum separately so isolated stalls stay visible.
// This measures submission on the window thread, not scanout latency.
func BenchmarkNativeMixedFrames(b *testing.B) {
	benchmarkNativeMixedFrames(b, false, "")
}

// The historical series writes to all sources, including the inactive ones.
// Replaying the same bytes can then measure a cache hit on the next scene.
// Keep that comparison and measure actual edits separately with the same work.
func BenchmarkNativeChangingFrames(b *testing.B) {
	benchmarkNativeMixedFrames(b, true, "")
}

// Exercise fresh strings beyond the shaping and atlas cache budgets.
func BenchmarkNativeTextFrames(b *testing.B) {
	benchmarkNativeMixedFrames(b, true, "text")
}

// Follow a small object through three traversals including reversals.
func BenchmarkNativeMovingFrames(b *testing.B) {
	benchmarkNativeMixedFrames(b, true, "move")
}

// The gate sits between drawing and presentation. Instrument only the
// benchmark window so regular builds need no per-frame timers.
type timedPresentGate struct {
	presentGate
	start uint64
}

func (g *timedPresentGate) requestFrame() {
	g.presentGate.requestFrame()
	g.start = glfw.GetTimerValue()
}

func benchmarkNativeMixedFrames(b *testing.B, changing bool, only string) {
	const w, h = 512, 300
	padded := image.NewRGBA(image.Rect(0, 0, w+3, h+4)).SubImage(image.Rect(1, 2, w+1, h+2)).(*image.RGBA)
	alpha := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			padded.SetRGBA(x+1, y+2, color.RGBA{R: byte(x), G: byte(y), B: byte(y * x), A: 255})
			alpha.SetNRGBA(x, y, color.NRGBA{R: byte(x), G: byte(y), B: byte(y * x), A: byte(31 + x%225)})
		}
	}
	packed := image.NewRGBA(alpha.Rect)
	draw.Draw(packed, packed.Rect, padded, padded.Bounds().Min, draw.Src)
	large := image.NewNRGBA(image.Rect(0, 0, 1440, 900))
	for k := range large.Pix {
		large.Pix[k] = byte(k / 13)
	}
	opaque := image.NewNRGBA(large.Bounds())
	copy(opaque.Pix, large.Pix)
	for i := 3; i < len(opaque.Pix); i += 4 {
		opaque.Pix[i] = 255
	}

	var win *window
	var software bool
	var gate timedPresentGate
	runOnMain(func() {
		win = d.CreateWindow("Обновление графики Granio").(*window)
		win.SetPadded(false)
		win.Resize(granio.NewSize(800, 520))
		win.SetContent(canvas.NewRectangle(color.NRGBA{B: 100, A: 255}))
		win.Show()
		gate.presentGate = win.frame
		win.frame = &gate
		software = win.softwareRendering()
	})
	defer runOnMain(win.Close)
	if software {
		b.Skip("requires GRANIO_RENDERER=opengl")
	}
	var source image.Image = padded
	raster := canvas.NewRaster(func(int, int) image.Image { return source })
	marker := canvas.NewRectangle(color.NRGBA{B: 100, G: 230, A: 230})
	var rows [18]*canvas.Text
	paint := func() { win.runFrame(func() { d.repaintWindow(win) }) }
	runOnMain(func() {
		raster.Resize(granio.NewSize(w, h))
		raster.Move(granio.NewPos(265, 85))
		marker.Resize(granio.NewSize(24, 22))
		marker.Move(granio.NewPos(270, 418))
		marker.CornerRadius = 6
		objs := []granio.CanvasObject{raster, marker}
		for i := range rows {
			item := canvas.NewText("Начало 123456", color.White)
			item.TextSize = 15
			item.Move(granio.NewPos(6, 5+float32(i)*26))
			item.Resize(granio.NewSize(235, 24))
			rows[i] = item
			r := canvas.NewRectangle(color.NRGBA{R: 25, G: 40, B: 112, A: 170})
			r.Resize(granio.NewSize(6, 25))
			r.CornerRadius = 2
			r.Move(granio.NewPos(243, 5+float32(i)*26))
			objs = append(objs, item, r)
		}
		win.SetContent(container.NewWithoutLayout(objs...))
		paint()
	})
	scenes := []struct {
		name   string
		src    image.Image
		edges  bool
		frames int
	}{
		{"text", padded, false, 81},
		{"stride", padded, false, 81},
		{"alpha", alpha, false, 81},
		{"move", alpha, false, 81},
		{"strideEdges", padded, true, 81},
		{"alphaEdges", alpha, true, 81},
		{"packed", packed, false, 81},
		{"packedEdges", packed, true, 81},
		{"large", large, false, 35},
		{"largeEdges", large, true, 35},
		{"opaque", opaque, true, 35},
	}
	switch only {
	case "text":
		scenes = scenes[:1]
		scenes[0].frames = 567
	case "move":
		scenes = scenes[3:4]
		scenes[0].frames = 243
	}
	var phase byte
	update := func(name string, edges bool, i int) {
		switch name {
		case "move":
			if only == "move" {
				i %= 162
				i = min(i, 162-i)
			}
			marker.Move(granio.NewPos(float32(270+i*3), 418))
		case "text":
			for j, it := range rows {
				it.Text = fmt.Sprintf("Запись %04d · №%02d, ё АВ", i, j)
				win.canvas.Refresh(it)
			}
		default:
			// Keep the source-side work equal across raster scenes.
			value := byte(i) ^ phase
			padded.Pix[(i%h)*padded.Stride] = value
			alpha.Pix[(i%h)*alpha.Stride+1] = value
			packed.Pix[(i%h)*packed.Stride] = value
			y := large.Stride * (i*7%800 + 50)
			for x := y + 1024; x < y+2048; x += 4 {
				large.Pix[x] = byte(5*i) ^ phase
				large.Pix[x+3] = 255
				opaque.Pix[x] = byte(5*i) ^ phase
			}
			if edges {
				switch source {
				case padded:
					padded.Pix[0], padded.Pix[(h-1)*padded.Stride+w*4-1] = value, value
				case packed:
					packed.Pix[0], packed.Pix[len(packed.Pix)-4] = value, value
				case alpha:
					alpha.Pix[0], alpha.Pix[len(alpha.Pix)-1] = value, value
				case large:
					large.Pix[0], large.Pix[len(large.Pix)-1] = value, value
					large.Pix[large.Stride*450+2880] = value + 150
				case opaque:
					opaque.Pix[0], opaque.Pix[len(opaque.Pix)-4] = value, value
				}
			}
			win.canvas.Refresh(raster)
		}
		paint()
	}

	// Go's clock can return the same tick before and after a small move on
	// Windows. Use the same high-resolution timer for every scenario.
	frequency := glfw.GetTimerFrequency()
	if frequency == 0 {
		b.Fatal("GLFW timer unavailable")
	}
	micros := func(ticks uint64) float64 { return float64(ticks) * 1e6 / float64(frequency) }
	sortAndP95 := func(samples []uint64) float64 {
		slices.Sort(samples)
		return micros(samples[len(samples)*95/100])
	}
	requireDXGI := os.Getenv("GRANIO_REQUIRE_DXGI") == "1"
	requireFence := os.Getenv("GRANIO_REQUIRE_FENCE") == "1"
	var frameErr error
	var flips, fenced int
	var count int
	for _, scene := range scenes {
		count += scene.frames
	}
	samples := make([]uint64, count)
	metrics := make([]float64, len(scenes))
	var mixed, p99, textP99 float64
	var slowText, slowTextBefore, slowTextSubmit uint64
	var worst, beforePresent, throughPresent uint64
	var worstScene string
	var worstIndex int
	b.ResetTimer()
	for range b.N {
		runOnMain(func() {
			if source != padded {
				source = padded
				marker.Move(granio.NewPos(270, 418))
				win.canvas.Refresh(raster)
				paint()
			}
			offset := 0
			for idx, scene := range scenes {
				source = scene.src
				if changing {
					phase += 83
				}
				for i := range 8 {
					update(scene.name, scene.edges, i)
				}
				p := win.presentation.dxgi
				var before uint64
				if p != nil {
					before = p.frames
				}
				part := samples[offset : offset+scene.frames]
				for i := range part {
					if scene.name == "move" {
						time.Sleep(4 * time.Millisecond)
					}
					gate.start = 0
					start := glfw.GetTimerValue()
					update(scene.name, scene.edges, i+8)
					end := glfw.GetTimerValue()
					part[i] = end - start
					// Matching totals can hide a deferred update followed by a double flip.
					// Check every source update after stopping its clock.
					if requireDXGI || requireFence {
						want := before + uint64(i+1)
						if p == nil || win.presentation.dxgi != p || p.frames != want ||
							!p.queued.Empty() || requireFence && p.timeline == nil {
							frameErr = fmt.Errorf("DXGI did not accept exactly one frame for %s[%d]", scene.name, i)
							return
						}
					}
					if scene.name == "text" && part[i] > slowText {
						slowText, slowTextBefore, slowTextSubmit = part[i], part[i], 0
						if gate.start >= start && gate.start <= end {
							slowTextBefore, slowTextSubmit = gate.start-start, end-gate.start
						}
					}
					if part[i] > worst {
						worst, worstScene, worstIndex = part[i], scene.name, i
						beforePresent, throughPresent = worst, 0
						if gate.start >= start && gate.start <= end {
							beforePresent, throughPresent = gate.start-start, end-gate.start
						}
					}
				}
				if p != nil {
					flips += int(p.frames - before)
					if p.timeline != nil {
						fenced += int(p.frames - before)
					}
				}
				metrics[idx] += sortAndP95(part)
				if scene.name == "text" {
					textP99 += micros(part[len(part)*99/100])
				}
				offset += scene.frames
			}
			mixed += sortAndP95(samples[:offset])
			p99 += micros(samples[offset*99/100])
		})
		if frameErr != nil {
			b.Fatal(frameErr)
		}
	}
	b.StopTimer()
	for i, scene := range scenes {
		b.ReportMetric(metrics[i]/float64(b.N), scene.name+"-p95-us")
	}
	if micros(worst) >= 8000 {
		b.Logf("slowest frame: %s[%d], %.3f ms (before present %.3f ms, present and release %.3f ms)",
			worstScene, worstIndex, micros(worst)/1000, micros(beforePresent)/1000, micros(throughPresent)/1000)
	}
	if only != "move" {
		b.ReportMetric(textP99/float64(b.N), "text-p99-us")
		b.ReportMetric(micros(slowText), "text-max-us")
		b.ReportMetric(micros(slowTextBefore), "text-max-before-us")
		b.ReportMetric(micros(slowTextSubmit), "text-max-submit-us")
	}
	// Never accept a faster run that skipped work or fell back mid-series.
	if expected := count * b.N; requireDXGI && flips != expected {
		b.Fatalf("DXGI accepted %d of %d frames", flips, expected)
	} else if requireFence && fenced != expected {
		b.Fatalf("fence path accepted %d of %d frames", fenced, expected)
	}
	b.ReportMetric(float64(fenced)/float64(b.N), "fence-frames/op")
	b.ReportMetric(micros(worst), "worst-us")
	b.ReportMetric(p99/float64(b.N), "mixed-p99-us")
	b.ReportMetric(mixed/float64(b.N), "mixed-p95-us")
	b.ReportMetric(float64(flips)/float64(b.N), "dxgi-frames/op")
}
