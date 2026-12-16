// Package gl provides a full Fyne render implementation using system OpenGL libraries.
package gl

import (
	"fmt"
	"image"
	"image/color"
	"math"

	"github.com/Uzer007-admin/granio/v3"
	"github.com/Uzer007-admin/granio/v3/canvas"
	"github.com/Uzer007-admin/granio/v3/internal"
	"github.com/Uzer007-admin/granio/v3/internal/driver"
	paint "github.com/Uzer007-admin/granio/v3/internal/painter"
)

// Painter defines the functionality of our OpenGL based renderer
type Painter interface {
	// Init tell a new painter to initialize, usually called after a context is available
	Init()
	// Capture requests that the specified canvas be drawn to an in-memory image
	Capture(granio.Canvas) image.Image
	// Clear tells our painter to prepare a fresh paint
	Clear()
	// Free is used to indicate that a certain canvas object is no longer needed
	Free(granio.CanvasObject)
	// MaxTextureSize returns the largest texture dimension supported by the GL driver, or 0 if not yet known
	MaxTextureSize() int
	// Paint a single granio.CanvasObject but not its children.
	Paint(granio.CanvasObject, granio.Position, granio.Size, *internal.ClipItem)
	// SetFrameBufferScale tells us when we have more than 1 framebuffer pixel for each output pixel
	SetFrameBufferScale(float32)
	// SetOutputSize is used to change the resolution of our output viewport
	SetOutputSize(int, int)
	// StartClipping tells us that the following paint actions should be clipped to the specified area.
	StartClipping(granio.Position, granio.Size)
	// StopClipping stops clipping paint actions.
	StopClipping()
}

// NewPainter creates a new GL based renderer for the provided canvas.
// If it is a master painter it will also initialize OpenGL
func NewPainter(c granio.Canvas, ctx driver.WithContext) Painter {
	p := &painter{canvas: c, contextProvider: ctx}
	p.SetFrameBufferScale(1.0)
	return p
}

type painter struct {
	bindContext         func() // deferred WGL binding, scoped to a regular opaque frame
	atlas               paint.GlyphAtlas
	atlasTex            Texture
	atlasTexValid       bool // whether atlasTex has been allocated
	atlasFormat         uint32
	atlasAlignment      int
	atlasMask           []byte
	bindings            drawBindings
	blurKernel          blurKernel // cached 1D kernel texture on GPU
	blurSnap            blurSnap   // cached texture for GPU-side blur snapshot
	canvas              granio.Canvas
	capture             captureBackend
	clippedTextTextures map[*canvas.Text]clippedTextTexture
	contextProvider     driver.WithContext
	ctx                 context
	fbHeight            int       // current framebuffer height in pixels
	glyphPending        []float32 // either quad instances or individual vertices
	glyphUploaded       int       // unchanged prefix of the glyph VBO, in floats
	glyphBounds         quadBounds
	initInstances       func()
	drawInstances       func(int)
	linePending         []float32 // queued line vertices, lineVertexFloats each
	scissorBox          [4]int32
	scissorKnown        bool
	scissorEnabled      bool
	maxTextureSize      int
	materials           materialPipeline
	materialUnavailable bool
	materialGeneration  uint64
	pixScale            float32 // pre-calculate scale*texScale for each draw
	programs            *programs
	quadScratch         []paint.GlyphQuad // one string's glyph quads, reused
	rasters             map[*canvas.Raster]rasterStorage
	rasterUpload        textureUpload
	shaderPrograms      map[string]*shaderState // lazily compiled programs for user shaders, keyed by Shader.Name
	stats               drawStats               // FYNE_GL_DEBUG counters
	texScale            float32
	vertices            []float32 // updateBuffer's upload buffer, reused
	windowSurface       WindowSurfaceMode
	windowBackdropTint  color.NRGBA
}

// Declare conformity to Painter interface
var _ Painter = (*painter)(nil)

func (p *painter) Clear() {
	p.clearFrame(image.Rectangle{})
}

func (p *painter) clearFrame(region image.Rectangle) {
	p.bindings.reset()
	p.atlasAlignment = 0 // capture and native callbacks may change UNPACK_ALIGNMENT
	if p.scissorEnabled {
		p.ctx.Disable(scissorTest)
		p.scissorEnabled = false
	}
	p.scissorKnown = false
	if p.materials != nil {
		p.materials.ResetFrame()
	}
	if glDebug {
		p.startFrame()
	}
	// Anything still queued belongs to a frame that is about to be wiped.
	p.glyphPending = p.glyphPending[:0]
	p.linePending = p.linePending[:0]
	p.atlas.BeginFrame()
	if !region.Empty() {
		p.scissorRect(region)
	}
	r, g, b, a := p.windowClearColor()
	p.ctx.ClearColor(r, g, b, a)
	p.ctx.Clear(bitColorBuffer | bitDepthBuffer)
	p.logError()
}

func (p *painter) Free(obj granio.CanvasObject) {
	p.materialGeneration++
	// Shader programs are immutable and compiled once per Shader.Name, living for
	// the lifetime of the GL context like the built-in shader programs. They are
	// deliberately not freed here: Free is also called for every object on each
	// Refresh (see Canvas.FreeDirtyTextures), so freeing would recompile the
	// program - and reset its animation clock - every single frame.
	if text, ok := obj.(*canvas.Text); ok {
		p.freeClippedTextTexture(text)
	}
	if r, ok := obj.(*canvas.Raster); ok {
		delete(p.rasters, r)
		if p.rasterUpload.owner == r || len(p.rasters) == 0 {
			p.rasterUpload.release()
		}
	}
	p.freeTexture(obj)
}

func (p *painter) MaxTextureSize() int {
	return p.maxTextureSize
}

func (p *painter) Paint(obj granio.CanvasObject, pos granio.Position, frame granio.Size, clip *internal.ClipItem) {
	if !obj.Visible() {
		return
	}

	if !inPaintClip(pos, obj.Size(), frame, clip) {
		return
	}

	if !glDebug {
		p.drawObject(obj, pos, frame, clip)
		return
	}
	draws, batches := p.stats.draws, p.stats.batches
	p.drawObject(obj, pos, frame, clip)
	// A batch flushed while drawing obj carried earlier objects, not obj.
	p.countDraws(obj, p.stats.draws-draws-(p.stats.batches-batches))
}

func inPaintClip(pos granio.Position, size, frame granio.Size, clip *internal.ClipItem) bool {
	var clipPos granio.Position
	var clipSize granio.Size
	if clip != nil {
		clipPos, clipSize = clip.Rect()
	} else {
		clipSize = frame
	}
	return pos.Y <= clipPos.Y+clipSize.Height && pos.Y+size.Height >= clipPos.Y &&
		pos.X <= clipPos.X+clipSize.Width && pos.X+size.Width >= clipPos.X
}

func (p *painter) SetFrameBufferScale(scale float32) {
	p.texScale = scale
	p.pixScale = p.canvas.Scale() * p.texScale
}

func (p *painter) SetOutputSize(width, height int) {
	p.ctx.Viewport(0, 0, width, height)
	p.fbHeight = height
	p.logError()
}

func (p *painter) SetUniform1f(pState programState, name string, v float32) {
	u := p.getUniformLocation(pState, name)
	if u.prev[0] == v {
		return
	}
	u.prev[0] = v
	p.ctx.Uniform1f(u.ref, v)
}

func (p *painter) SetUniform1i(pState programState, name string, v int32) {
	u := p.getUniformLocation(pState, name)
	fv := float32(v)
	if u.prev[0] == fv {
		return
	}
	u.prev[0] = fv
	p.ctx.Uniform1i(u.ref, v)
}

func (p *painter) SetUniform1fv(pState programState, name string, v []float32) {
	u := p.getUniformLocation(pState, name)
	if float32SlicesEqual(u.prevv, v) {
		return
	}
	u.prevv = append(u.prevv[:0], v...)
	p.ctx.Uniform1fv(u.ref, v)
}

func (p *painter) SetUniform2f(pState programState, name string, v0, v1 float32) {
	u := p.getUniformLocation(pState, name)
	if u.prev[0] == v0 && u.prev[1] == v1 {
		return
	}
	u.prev[0] = v0
	u.prev[1] = v1
	p.ctx.Uniform2f(u.ref, v0, v1)
}

func (p *painter) SetUniform2fv(pState programState, name string, v []float32) {
	u := p.getUniformLocation(pState, name)
	if float32SlicesEqual(u.prevv, v) {
		return
	}
	u.prevv = append(u.prevv[:0], v...)
	p.ctx.Uniform2fv(u.ref, v)
}

func (p *painter) SetUniform4f(pState programState, name string, v0, v1, v2, v3 float32) {
	u := p.getUniformLocation(pState, name)
	if u.prev[0] == v0 && u.prev[1] == v1 && u.prev[2] == v2 && u.prev[3] == v3 {
		return
	}
	u.prev[0] = v0
	u.prev[1] = v1
	u.prev[2] = v2
	u.prev[3] = v3
	p.ctx.Uniform4f(u.ref, v0, v1, v2, v3)
}

func (p *painter) StartClipping(pos granio.Position, size granio.Size) {
	x0 := int32(p.textureScale(pos.X))
	x1 := int32(p.textureScale(pos.X + size.Width))
	y0 := int32(p.textureScale(pos.Y))
	y1 := int32(p.textureScale(pos.Y + size.Height))
	height := p.fbHeight
	if height <= 0 {
		height = int(p.textureScale(p.canvas.Size().Height))
	}
	// Round the edges together with the intersected parent clip. At fractional
	// scales the rounded origin plus a rounded length can add an extra pixel.
	box := [4]int32{x0, scissorCoordinate(height) - y1, max(0, x1-x0), max(0, y1-y0)}
	p.setScissor(box)
}

func scissorCoordinate(pixel int) int32 {
	if pixel > math.MaxInt32 {
		return math.MaxInt32
	}
	if pixel < math.MinInt32 {
		return math.MinInt32
	}
	return int32(pixel)
}

func (p *painter) scissorRect(region image.Rectangle) {
	p.setScissor([4]int32{scissorCoordinate(region.Min.X), scissorCoordinate(p.fbHeight - region.Max.Y), scissorCoordinate(region.Dx()), scissorCoordinate(region.Dy())})
}

func (p *painter) setScissor(box [4]int32) {
	if p.scissorEnabled && p.scissorKnown && box == p.scissorBox {
		return
	}
	p.FlushGlyphs() // queued quads belong to the outgoing scissor rectangle
	if !p.scissorKnown || box != p.scissorBox {
		p.ctx.Scissor(box[0], box[1], box[2], box[3])
		p.scissorBox, p.scissorKnown = box, true
	}
	if !p.scissorEnabled {
		p.ctx.Enable(scissorTest)
		p.scissorEnabled = true
	}
	p.logError()
}

func (p *painter) StopClipping() {
	if !p.scissorEnabled {
		return
	}
	p.FlushGlyphs() // as in StartClipping: draw under the rectangle still in force
	p.ctx.Disable(scissorTest)
	p.scissorEnabled = false
	p.logError()
}

func (p *painter) UpdateVertexArray(pState programState, name string, size, stride, offset int) {
	a := p.attribLocation(pState, name)
	p.setVertexFormat(a, size, stride*floatSize, offset*floatSize)
	p.logError()
}

// A UI often needs only text, rounded rectangles and images. Link each
// built-in program on its first draw, sharing vertex stages in this context.
// A non-nil uniform map marks a linked program even for WebGL, where handles
// are not necessarily comparable.
type builtinID uint8

const (
	builtinArbitraryPolygon builtinID = iota
	builtinArc
	builtinBezierCurve
	builtinBlur
	builtinEllipse
	builtinGlyph
	builtinLine
	builtinPolygon
	builtinRectangle
	builtinRoundRectangle
	builtinSimple
)

const (
	plainStage = iota
	texturedStage
	glyphStage
	lineStage
	quadStage
)

var (
	vertexSources   = [...][]byte{shaderVertPassthrough2D, shaderVertTexturedPassthrough2D, shaderVertGlyph, shaderVertLine, shaderVertQuad}
	builtinPrograms = [...]struct {
		stage    int
		fragment []byte
		size     int
	}{
		builtinArbitraryPolygon: {quadStage, shaderFragArbitraryPolygon, coordinatesSizeRectangle},
		builtinArc:              {quadStage, shaderFragArc, coordinatesSizeRectangle},
		builtinBezierCurve:      {quadStage, shaderFragBezierCurve, coordinatesSizeRectangle},
		builtinBlur:             {texturedStage, shaderFragBlur, coordinatesSizeRectangleWithTexture},
		builtinEllipse:          {quadStage, shaderFragEllipse, coordinatesSizeRectangle},
		builtinGlyph:            {glyphStage, shaderFragGlyph, 6 * glyphVertexFloats},
		builtinLine:             {lineStage, shaderFragLine, coordinatesSizeLine},
		builtinPolygon:          {quadStage, shaderFragPolygon, coordinatesSizeRectangle},
		builtinRectangle:        {quadStage, shaderFragRectangle, coordinatesSizeRectangle},
		builtinRoundRectangle:   {quadStage, shaderFragRoundRectangle, coordinatesSizeRectangle},
		builtinSimple:           {quadStage, shaderFragSimple, coordinatesSizeRectangleWithTexture},
	}
)

func (p *painter) builtin(id builtinID) programState {
	state := &p.programs.linked[id]
	if state.uniforms != nil {
		return *state
	}
	spec := &builtinPrograms[id]
	ref, err := p.programWithStage(spec.stage, spec.fragment)
	if err != nil {
		panic(err)
	}
	var buffer Buffer
	if spec.stage == quadStage {
		if !p.programs.quadReady {
			// Share immutable corners within the context. Preserve the
			// original triangle diagonal and winding of both layouts.
			p.programs.quad = p.ctx.CreateBuffer()
			p.bindArrayBuffer(p.programs.quad)
			p.ctx.BufferData(arrayBuffer, []float32{
				0, 0, 1, 0, 0, 1, 1, 1, // vector shapes
				0, 1, 0, 0, 1, 1, 1, 0, // textured images
			}, staticDraw)
			p.programs.quadReady = true
		}
		buffer = p.programs.quad
	} else {
		buffer = p.createBuffer(spec.size)
	}
	*state = programState{ref: ref, buff: buffer, uniforms: make(map[string]*uniformState), attributes: make(map[string]Attribute)}
	return *state
}

// Built-ins, material masks and user programs can share the same vertex
// stage. A fragment compilation error must leave the shared stage usable.
func (p *painter) programWithStage(stage int, fragment []byte) (Program, error) {
	vertex := &p.programs.vertices[stage]
	if !vertex.compiled {
		shader, err := p.compileShader(string(vertexSources[stage]), vertexShader)
		if err != nil {
			return noProgram, err
		}
		vertex.ref, vertex.compiled = shader, true
	}
	return p.linkProgram(vertex.ref, fragment)
}

func (p *painter) compileShader(source string, shaderType uint32) (Shader, error) {
	shader := p.ctx.CreateShader(shaderType)

	p.ctx.ShaderSource(shader, source)
	p.logError()
	p.ctx.CompileShader(shader)
	p.logError()

	info := p.ctx.GetShaderInfoLog(shader)
	if p.ctx.GetShaderi(shader, compileStatus) == glFalse {
		p.ctx.DeleteShader(shader)
		return noShader, fmt.Errorf("failed to compile OpenGL shader:\n%s\n>>> SHADER SOURCE\n%s\n<<< SHADER SOURCE", info, source)
	}

	// The info is probably a null terminated string.
	// An empty info has been seen as "\x00" or "\x00\x00".
	if len(info) > 0 && info != "\x00" && info != "\x00\x00" {
		fmt.Printf("OpenGL shader compilation output:\n%s\n>>> SHADER SOURCE\n%s\n<<< SHADER SOURCE\n", info, source)
	}

	return shader, nil
}

// createProgram compiles and links the given vertex and fragment shader sources into a program.
func (p *painter) createProgram(vertexSrc, fragmentSrc []byte) (Program, error) {
	vertShader, err := p.compileShader(string(vertexSrc), vertexShader)
	if err != nil {
		return noProgram, err
	}
	defer p.ctx.DeleteShader(vertShader)
	return p.linkProgram(vertShader, fragmentSrc)
}

func (p *painter) linkProgram(vertShader Shader, fragmentSrc []byte) (Program, error) {
	fragShader, err := p.compileShader(string(fragmentSrc), fragmentShader)
	if err != nil {
		return noProgram, err
	}

	// GL retains attached shaders while a linked program needs them.
	defer p.ctx.DeleteShader(fragShader)
	prog := p.ctx.CreateProgram()
	p.ctx.AttachShader(prog, vertShader)
	p.ctx.AttachShader(prog, fragShader)
	p.ctx.LinkProgram(prog)

	info := p.ctx.GetProgramInfoLog(prog)
	if p.ctx.GetProgrami(prog, linkStatus) == glFalse {
		p.ctx.DeleteProgram(prog)
		return noProgram, fmt.Errorf("failed to link OpenGL program:\n%s", info)
	}

	// The info is probably a null terminated string.
	// An empty info has been seen as "\x00" or "\x00\x00".
	if len(info) > 0 && info != "\x00" && info != "\x00\x00" {
		fmt.Printf("OpenGL program linking output:\n%s\n", info)
	}

	if glErr := p.ctx.GetError(); glErr != 0 {
		p.ctx.DeleteProgram(prog)
		return noProgram, fmt.Errorf("failed to link OpenGL program; error code: %x", glErr)
	}

	p.bindProgram(prog)

	return prog, nil
}

func (p *painter) attribLocation(pState programState, name string) Attribute {
	a, ok := pState.attributes[name]
	if !ok {
		a = p.ctx.GetAttribLocation(pState.ref, name)
		pState.attributes[name] = a
	}

	return a
}

func (p *painter) getUniformLocation(pState programState, name string) *uniformState {
	u, ok := pState.uniforms[name]
	if !ok {
		u = &uniformState{ref: p.ctx.GetUniformLocation(pState.ref, name)}
		pState.uniforms[name] = u
	}

	return u
}

func (p *painter) logError() {
	logGLError(p.ctx.GetError)
}

type blurKernel struct {
	radius   float32
	tex      Texture
	texValid bool // whether tex has been allocated
}

type blurSnap struct {
	height   int
	tex      Texture
	texValid bool // whether tex has been allocated
	width    int
}

type programState struct {
	ref        Program
	buff       Buffer
	uniforms   map[string]*uniformState
	attributes map[string]Attribute
}

type vertexStage struct {
	ref      Shader
	compiled bool
}

type programs struct {
	quad      Buffer
	quadReady bool
	vertices  [len(vertexSources)]vertexStage
	linked    [len(builtinPrograms)]programState
}

// shaderState caches a user shader's compiled program and uploaded textures.
// valid is false when the source failed to compile, so we can record the
// failure without comparing the (not always comparable) program reference.
type shaderState struct {
	program  programState
	valid    bool
	textures map[string]*shaderTexture // uploaded textures, keyed by uniform name
	samplers []string                  // sorted names of the live textures
}

// shaderTexture is a GPU texture uploaded for a shader, remembering the source
// image so we only re-upload when it is replaced.
type shaderTexture struct {
	tex        Texture
	src        image.Image
	comparable bool // value-backed images may contain slices
}

type uniformState struct {
	ref   Uniform
	prev  [4]float32
	prevv []float32
}

func float32SlicesEqual(a, b []float32) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
