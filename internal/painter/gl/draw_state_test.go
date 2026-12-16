//go:build !wasm && !test_web_driver && !android && !ios && !mobile

package gl

import (
	"image"
	"image/color"
	"testing"

	"github.com/Uzer007-admin/granio/v3"
	"github.com/Uzer007-admin/granio/v3/canvas"
	"github.com/Uzer007-admin/granio/v3/internal/cache"
	paint "github.com/Uzer007-admin/granio/v3/internal/painter"
	"github.com/stretchr/testify/require"
)

type bindingCounter struct {
	context
	programs, buffers, blends, enables, formats int
}

type shaderCounter struct {
	bindingCounter
	vertex, fragment, links uint32
	deletedShaders          []Shader
	deletedPrograms         []Program
	reject                  Shader
	badLink                 bool
}

func (c *shaderCounter) DeleteShader(s Shader)   { c.deletedShaders = append(c.deletedShaders, s) }
func (c *shaderCounter) DeleteProgram(p Program) { c.deletedPrograms = append(c.deletedPrograms, p) }

func (c *shaderCounter) GetShaderi(s Shader, _ uint32) int {
	if s == c.reject {
		return glFalse
	}
	return 1
}

func (c *shaderCounter) GetProgrami(Program, uint32) int {
	if c.badLink {
		return glFalse
	}
	return 1
}

func (c *shaderCounter) CreateShader(stage uint32) Shader {
	if stage == vertexShader {
		c.vertex++
	} else {
		c.fragment++
	}
	return Shader(c.vertex + c.fragment)
}
func (c *shaderCounter) CreateProgram() Program             { return Program(c.links + 1) }
func (c *shaderCounter) LinkProgram(Program)                { c.links++ }
func (c *shaderCounter) CreateBuffer() Buffer               { return Buffer(c.links) }
func (*shaderCounter) BufferData(uint32, []float32, uint32) {}
func (*shaderCounter) AttachShader(Program, Shader)         {}
func (*shaderCounter) ShaderSource(Shader, string)          {}
func (*shaderCounter) CompileShader(Shader)                 {}
func (*shaderCounter) GetShaderInfoLog(Shader) string       { return "" }
func (*shaderCounter) GetProgramInfoLog(Program) string     { return "" }
func (*shaderCounter) GetError() uint32                     { return 0 }

func TestShaderFailuresReleasePrivateResources(t *testing.T) {
	ctx := &shaderCounter{reject: 2}
	p := &painter{ctx: ctx, programs: &programs{}}
	_, err := p.programWithStage(quadStage, nil)
	require.Error(t, err)
	require.Equal(t, []Shader{2}, ctx.deletedShaders)
	ctx.badLink = true
	_, err = p.programWithStage(quadStage, nil)
	require.Error(t, err)
	require.Equal(t, []Program{1}, ctx.deletedPrograms)
	ctx.badLink = false
	p.builtin(builtinRectangle)
	require.Equal(t, uint32(1), ctx.vertex)
	require.Equal(t, []Shader{2, 3, 4}, ctx.deletedShaders)
	ctx.reject = 6
	_, err = p.createProgram(nil, nil)
	require.Error(t, err)
	require.Equal(t, []Shader{2, 3, 4, 6, 5}, ctx.deletedShaders)
}

type samplerCounter struct {
	shaderCounter
	created       uint32
	deleted       []Texture
	active, bound int
}

func (c *samplerCounter) CreateTexture() Texture { c.created++; return Texture(c.created) }

func (c *samplerCounter) DeleteTexture(tex Texture)                               { c.deleted = append(c.deleted, tex) }
func (c *samplerCounter) ActiveTexture(uint32)                                    { c.active++ }
func (c *samplerCounter) BindTexture(uint32, Texture)                             { c.bound++ }
func (*samplerCounter) GetUniformLocation(Program, string) Uniform                { return 1 }
func (*samplerCounter) Uniform1i(Uniform, int32)                                  {}
func (*samplerCounter) TexParameteri(uint32, uint32, int32)                       {}
func (*samplerCounter) TexImage2D(uint32, int, int, int, uint32, uint32, []uint8) {}

type glyphUploadCounter struct {
	samplerCounter
	uploads, draws int
	data           []float32
}

func (*glyphUploadCounter) GetAttribLocation(Program, string) Attribute { return 1 }
func (c *glyphUploadCounter) DrawArrays(uint32, int, int)               { c.draws++ }
func (c *glyphUploadCounter) BufferData(_ uint32, data []float32, _ uint32) {
	c.uploads++
	c.data = append(c.data[:0], data...)
}

func TestGlyphBufferReusesOnlyUnchangedVertices(t *testing.T) {
	for _, instanced := range []bool{false, true} {
		ctx := &glyphUploadCounter{}
		p := &painter{ctx: ctx, programs: &programs{}}
		initBatch := func() {
			if instanced {
				p.drawInstances = func(int) { ctx.draws++ }
			}
		}
		initBatch()
		q := paint.GlyphQuad{X1: 1, Y1: 2, X2: 3, Y2: 4, U1: .1, V1: .2, U2: .3, V2: .4}
		col := [4]float32{1, .2, .5, .9}
		draw := func(count, uploads int) {
			t.Helper()
			before := ctx.draws
			for range count {
				p.pushQuad(q, col, 100, 50)
			}
			vertices := p.glyphPending
			p.FlushGlyphs()
			require.Equal(t, before+1, ctx.draws)
			require.Equal(t, uploads, ctx.uploads)
			require.GreaterOrEqual(t, len(ctx.data), len(vertices))
			require.Equal(t, vertices, ctx.data[:len(vertices)])
		}
		draw(3, 1)
		draw(3, 1)
		draw(1, 1)
		draw(3, 1)
		q.V2 += .01
		draw(3, 2)
		q.X2++
		draw(3, 3)
		col[3] = .8
		draw(3, 4)
		draw(4, 5)
		// An abandoned frame can overwrite the CPU slice without uploading.
		q.Y1++
		p.pushQuad(q, col, 100, 50)
		p.glyphPending = p.glyphPending[:0]
		draw(4, 6)
		p.resetAtlas()
		initBatch()
		draw(4, 7)
	}
}

func TestTextureBindingsLifetime(t *testing.T) {
	ctx := &samplerCounter{}
	p := &painter{ctx: ctx}
	for _, unit := range []uint32{texture0, texture0, texture1, texture0, texture1} {
		p.bindTexture(unit, 7)
	}
	require.Equal(t, 4, ctx.active)
	require.Equal(t, 2, ctx.bound)
	p.deleteTexture(7)
	p.bindTexture(texture1, 7)
	p.bindTexture(texture0, 7)
	require.Equal(t, 4, ctx.bound)
	p.bindings.reset()
	p.bindTexture(texture0, 7)
	require.Equal(t, 6, ctx.active)
	require.Equal(t, 5, ctx.bound)
	p.bindTexture(texture0+2, 9)
	p.bindTexture(texture0+2, 9)
	require.Equal(t, 7, ctx.bound)
	p.bindings.resetTextures()
	p.bindTexture(texture0, 7)
	require.Equal(t, 8, ctx.active)
	require.Equal(t, 8, ctx.bound)
}

type rasterCounter struct {
	samplerCounter
	defined, updated int
	last             []byte
}

func (c *rasterCounter) TexImage2D(_ uint32, _, _, _ int, _, _ uint32, data []byte) {
	c.defined++
	c.last = append(c.last[:0], data...)
}

func (c *rasterCounter) TexSubImage2D(_ uint32, _, _, _, _, _ int, _, _ uint32, data []byte) {
	c.updated++
	c.last = append(c.last[:0], data...)
}

func TestRasterStorageLifetime(t *testing.T) {
	ctx := &rasterCounter{}
	p := &painter{ctx: ctx, pixScale: 1}
	img := image.NewNRGBA(image.Rect(3, 4, 5, 6))
	var source image.Image = img
	calls := 0
	r := canvas.NewRaster(func(int, int) image.Image { calls++; return source })
	r.Resize(granio.NewSize(50, 60))
	defer p.Free(r)
	tex := p.rasterTexture(r)
	stamp := cache.ObjectTextureStamp(r)
	require.Equal(t, tex, p.rasterTexture(r))
	require.Equal(t, 1, calls)
	img.SetNRGBA(3, 4, color.NRGBA{R: 255, A: 128})
	p.InvalidateRaster(r)
	p.InvalidateRaster(r)
	require.Equal(t, 1, calls)
	require.Equal(t, tex, p.rasterTexture(r))
	require.True(t, stamp != cache.ObjectTextureStamp(r), "a new upload needs a distinct stamp even with identical metadata")
	require.Equal(t, []byte{128, 0, 0, 128}, ctx.last[:4])
	require.Len(t, ctx.last, 16)
	require.Equal(t, 1, ctx.defined)
	require.Equal(t, 1, ctx.updated)
	require.Equal(t, uint32(1), ctx.created)
	require.NotNil(t, p.rasterUpload.scratch)
	source = image.NewUniform(color.White)
	p.InvalidateRaster(r)
	require.Equal(t, tex, p.rasterTexture(r))
	require.Equal(t, 2, ctx.defined)
	require.Len(t, ctx.last, 4)
	r.ScaleMode = canvas.ImageScalePixels
	p.InvalidateRaster(r)
	require.NotEqual(t, tex, p.rasterTexture(r))
	require.Equal(t, []Texture{tex}, ctx.deleted)
	source = image.NewRGBA(image.Rectangle{})
	p.InvalidateRaster(r)
	require.Equal(t, noTexture, p.rasterTexture(r))
	require.Empty(t, p.rasters)
	require.Nil(t, p.rasterUpload.scratch)
	require.Len(t, ctx.deleted, 2)
	source = img
	p.rasterTexture(r)
	p.InvalidateRaster(r)
	p.Free(r)
	require.Empty(t, p.rasters)
	require.Len(t, ctx.deleted, 3)
	require.Equal(t, cache.TextureStamp{}, cache.ObjectTextureStamp(r))
}

func TestLargeRasterResizeRetiresInFlightStorage(t *testing.T) {
	ctx := &rasterCounter{}
	p := &painter{ctx: ctx, pixScale: 1}
	const w = 1024
	h := maxUploadBuffer / (4 * w)
	src := image.NewRGBA(image.Rect(0, 0, w, h))
	r := canvas.NewRaster(func(int, int) image.Image { return src })
	defer p.Free(r)
	first := p.rasterTexture(r)
	resize := func(height int) Texture {
		src = image.NewRGBA(image.Rect(0, 0, w, height))
		p.InvalidateRaster(r)
		return p.rasterTexture(r)
	}
	second := resize(h + 1)
	require.NotEqual(t, first, second)
	require.Equal(t, second, resize(h+1))
	require.Equal(t, uint32(2), ctx.created)
	require.Equal(t, []Texture{first}, ctx.deleted)
	require.Equal(t, 2, ctx.defined)
	require.Equal(t, 1, ctx.updated)
	require.NotEqual(t, second, resize(h+2))
	require.Equal(t, []Texture{first, second}, ctx.deleted)
}

func TestShaderSamplerLifetime(t *testing.T) {
	ctx := &samplerCounter{}
	p := &painter{ctx: ctx}
	state := &shaderState{program: programState{uniforms: make(map[string]*uniformState)}}
	img := image.NewUniform(color.White)
	shader := &canvas.Shader{Textures: map[string]image.Image{"z": img, "a": img}}
	bind := func() { p.bindShaderTextures(state, shader) }
	bind()
	require.Equal(t, []string{"a", "z"}, state.samplers)
	require.Zero(t, testing.AllocsPerRun(25, bind))
	require.Equal(t, uint32(2), ctx.created)
	old := state.textures["a"].tex
	delete(shader.Textures, "a")
	shader.Textures["b"] = img
	bind()
	require.Equal(t, []Texture{old}, ctx.deleted)
	require.Equal(t, []string{"b", "z"}, state.samplers)
	// Slice-backed implementations of image.Image cannot be compared with ==.
	type valueImage struct {
		image.Image
		_ []byte
	}
	shader.Textures["b"] = valueImage{Image: image.NewRGBA(image.Rect(0, 0, 1, 1))}
	bind()
	bind()
	shader.Textures = nil
	bind()
	require.Empty(t, state.textures)
	require.Empty(t, state.samplers)
	require.Len(t, ctx.deleted, int(ctx.created))
}

func TestBuiltInProgramsShareVertexStagesPerContext(t *testing.T) {
	for range 2 {
		ctx := &shaderCounter{}
		p := &painter{ctx: ctx, programs: &programs{}}
		require.Zero(t, ctx.links)
		rect := p.builtin(builtinRectangle)
		require.Equal(t, rect.ref, p.builtin(builtinRectangle).ref)
		require.Equal(t, uint32(1), ctx.links)
		ellipse := p.builtin(builtinEllipse)
		require.Equal(t, uint32(1), ctx.vertex)
		require.Equal(t, uint32(2), ctx.links)
		require.Equal(t, rect.buff, ellipse.buff)
		require.Equal(t, rect.buff, p.builtin(builtinSimple).buff)
		for id := range builtinPrograms {
			p.builtin(builtinID(id))
		}
		require.Equal(t, uint32(4), ctx.vertex)
		require.Equal(t, uint32(11), ctx.fragment)
		require.Equal(t, uint32(11), ctx.links)
		require.NotEqual(t, rect.ref, ellipse.ref)
		require.NotEqual(t, p.builtin(builtinSimple).buff, p.builtin(builtinBlur).buff)
		rect.uniforms["key"] = &uniformState{}
		require.Empty(t, ellipse.uniforms)
	}
}

type clipCounter struct {
	context
	boxes             [][4]int32
	enables, disables int
}

func (c *clipCounter) Scissor(x, y, w, h int32) { c.boxes = append(c.boxes, [4]int32{x, y, w, h}) }
func (c *clipCounter) Enable(uint32)            { c.enables++ }
func (c *clipCounter) Disable(uint32)           { c.disables++ }
func (*clipCounter) GetError() uint32           { return 0 }

func TestScissorAlignsFractionalEdgesAndReusesState(t *testing.T) {
	ctx := &clipCounter{}
	p := &painter{ctx: ctx, fbHeight: 120, pixScale: 1.25}
	start := func() { p.StartClipping(granio.NewPos(3, 5), granio.NewSize(8.6, 20)) }
	start()
	start()
	require.Equal(t, [][4]int32{{4, 89, 11, 25}}, ctx.boxes)
	p.StartClipping(granio.NewPos(5, 6), granio.NewSize(4, 17))
	start()
	require.Equal(t, [][4]int32{{4, 89, 11, 25}, {6, 91, 5, 21}, {4, 89, 11, 25}}, ctx.boxes)
	require.Equal(t, 1, ctx.enables)
	p.StopClipping()
	p.StopClipping()
	start()
	require.Len(t, ctx.boxes, 3)
	require.Equal(t, 2, ctx.enables)
	require.Equal(t, 1, ctx.disables)
}

func (c *bindingCounter) UseProgram(Program)                { c.programs++ }
func (c *bindingCounter) BindBuffer(uint32, Buffer)         { c.buffers++ }
func (c *bindingCounter) BlendFunc(uint32, uint32)          { c.blends++ }
func (c *bindingCounter) EnableVertexAttribArray(Attribute) { c.enables++ }
func (c *bindingCounter) VertexAttribPointerWithOffset(Attribute, int, uint32, bool, int, int) {
	c.formats++
}

func TestDrawBindingsReuseAndRestoreAfterExternalPass(t *testing.T) {
	ctx := &bindingCounter{}
	p := &painter{ctx: ctx}
	bind := func(buffer Buffer) {
		p.bindProgram(8)
		p.bindArrayBuffer(buffer)
		p.blendFunc(one, oneMinusSrcAlpha)
		p.setVertexFormat(0, 2, 16, 0)
	}

	bind(6)
	bind(6)
	require.Equal(t, [5]int{1, 1, 1, 1, 1}, [5]int{ctx.programs, ctx.buffers, ctx.blends, ctx.enables, ctx.formats})
	bind(7)
	require.Equal(t, [5]int{1, 2, 1, 1, 2}, [5]int{ctx.programs, ctx.buffers, ctx.blends, ctx.enables, ctx.formats})

	p.bindings.reset()
	bind(7)
	require.Equal(t, [5]int{2, 3, 2, 2, 3}, [5]int{ctx.programs, ctx.buffers, ctx.blends, ctx.enables, ctx.formats})
}
