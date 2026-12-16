//go:build windows && !wasm && !test_web_driver

package glfw

import (
	"fmt"
	"image"
	"runtime"
	"syscall"
	"unsafe"

	"github.com/Uzer007-admin/glfw/v3.5/glfw"
	"github.com/Uzer007-admin/granio/v3/internal/painter/gl"
	"golang.org/x/sys/windows"
)

// WGL owns the GL context and back buffer. DXGI receives a GPU texture
// through a shared fence or WGL_NV_DX_interop2 without CPU readback.
// All methods run on the window thread.
type wglDXGIPresenter struct {
	fenceAPI                              *frameFenceAPI
	timeline                              *frameFence
	moves                                 [3]image.Rectangle
	lastMove                              bool
	damage                                gl.DamageFrame
	pending                               image.Rectangle
	shift                                 image.Point
	queued                                image.Rectangle // copied, not yet accepted by DXGI
	retryOnly                             bool
	fullOnly, privateInterop, es          bool
	glValue                               int32
	region                                graphicsRegion
	hwnd, context                         uintptr
	device, immediate, swap, back, shared *graphicsCOM
	interop, object                       uintptr
	fbo, renderbuffer                     uint32
	width, height                         int
	swapWidth, swapHeight                 int
	maxDimension                          int
	frames                                uint64
	frameSubmitted                        bool // current swap-chain buffers have accepted a complete frame
	presentMethod, presentRegionMethod    uintptr
	d3d                                   windows.Handle
	owner                                 *dxgiDevice
	api                                   wglDXGIApi
	composition                           *wglComposition
}

// Индексы методов соответствуют интерфейсам Windows SDK: IUnknown,
// ID3D11Device, ID3D11DeviceContext4 и IDXGISwapChain.
type graphicsCOM struct{ vtable *[149]uintptr }

//go:uintptrescapes
func (c *graphicsCOM) call(method int, args ...uintptr) uintptr {
	values := [12]uintptr{uintptr(unsafe.Pointer(c))}
	copy(values[1:], args)
	r, _, _ := syscall.SyscallN(c.vtable[method], values[:len(args)+1]...)
	runtime.KeepAlive(c)
	return r
}

// Фиксированные аргументы исключают выделение вариадического среза
// на горячем пути CopyResource/Present.
//
//go:uintptrescapes
func (c *graphicsCOM) call2(method int, a, b uintptr) uintptr {
	r, _, _ := syscall.SyscallN(c.vtable[method], uintptr(unsafe.Pointer(c)), a, b)
	runtime.KeepAlive(c)
	return r
}

func releaseGraphicsCOM(c **graphicsCOM) {
	if *c != nil {
		(*c).call(2)
		*c = nil
	}
}

type graphicsError struct {
	operation string
	code      uint32
}

func (e graphicsError) Error() string { return fmt.Sprintf("%s: HRESULT 0x%08x", e.operation, e.code) }

func graphicsResult(operation string, result uintptr) error {
	if int32(result) < 0 {
		return graphicsError{operation, uint32(result)}
	}
	return nil
}

type wglDXGIApi struct {
	open, close, register, unregister, lock, unlock     uintptr
	genFBO, deleteFBO, bindFBO, genRB, deleteRB, bindRB uintptr
	attach, check, blit                                 uintptr
	getInteger, isEnabled, enable, disable, readBuffer  uintptr
	currentContext, getError                            uintptr
}

func loadWGLDXGIApi() (wglDXGIApi, error) {
	a := wglDXGIApi{}
	entries := []struct {
		name string
		out  *uintptr
	}{
		{"wglDXOpenDeviceNV", &a.open},
		{"wglDXCloseDeviceNV", &a.close},
		{"wglDXRegisterObjectNV", &a.register},
		{"wglDXUnregisterObjectNV", &a.unregister},
		{"wglDXLockObjectsNV", &a.lock},
		{"wglDXUnlockObjectsNV", &a.unlock},
		{"glGenFramebuffers", &a.genFBO},
		{"glDeleteFramebuffers", &a.deleteFBO},
		{"glBindFramebuffer", &a.bindFBO},
		{"glGenRenderbuffers", &a.genRB},
		{"glDeleteRenderbuffers", &a.deleteRB},
		{"glBindRenderbuffer", &a.bindRB},
		{"glFramebufferRenderbuffer", &a.attach},
		{"glCheckFramebufferStatus", &a.check},
		{"glBlitFramebuffer", &a.blit},
		{"glGetIntegerv", &a.getInteger},
		{"glIsEnabled", &a.isEnabled},
		{"glEnable", &a.enable},
		{"glDisable", &a.disable},
		{"glReadBuffer", &a.readBuffer},
		{"wglGetCurrentContext", &a.currentContext},
		{"glGetError", &a.getError},
	}
	if !glfw.ExtensionSupported("WGL_NV_DX_interop2") {
		return a, fmt.Errorf("WGL_NV_DX_interop2 is unavailable")
	}
	for _, entry := range entries {
		address := uintptr(glfw.GetProcAddress(entry.name))
		// Некоторые ICD возвращают эти значения вместо NULL при отказе.
		if address <= 3 || address == ^uintptr(0) {
			return a, fmt.Errorf("WGL/DXGI entry point %s is unavailable", entry.name)
		}
		*entry.out = address
	}
	return a, nil
}

type graphicsTextureDesc struct {
	width, height, mips, arraySize, format uint32
	sampleCount, sampleQuality             uint32
	usage, bind, cpuAccess, misc           uint32
}

var graphicsTexture2DIID = windows.GUID{Data1: 0x6f15aaf2, Data2: 0xd208, Data3: 0x4e89, Data4: [8]byte{0x9a, 0xb4, 0x48, 0x95, 0x35, 0xd3, 0x4f, 0x9c}}

func newWGLDXGIPresenter(hwnd uintptr, alpha bool) (_ *wglDXGIPresenter, err error) {
	current := glfw.GetCurrentContext()
	if current == nil || current.GetAttrib(glfw.ContextCreationAPI) != glfw.NativeContextAPI {
		return nil, fmt.Errorf("WGL/DXGI requires a native WGL context")
	}
	api := current.GetAttrib(glfw.ClientAPI)
	es := api == glfw.OpenGLESAPI
	if api != glfw.OpenGLAPI && (!es || alpha || current.GetAttrib(glfw.ContextVersionMajor) < 3) {
		return nil, fmt.Errorf("WGL/DXGI requires OpenGL or an opaque ES 3 surface")
	}
	if current.GetAttrib(glfw.DoubleBuffer) != glfw.True {
		return nil, fmt.Errorf("WGL/DXGI requires a double-buffered context")
	}
	a, err := loadWGLDXGIApi()
	if err != nil {
		return nil, err
	}
	context, _, _ := syscall.SyscallN(a.currentContext)
	if context == 0 {
		return nil, fmt.Errorf("WGL/DXGI requires a current WGL context")
	}
	// When external memory is unavailable, ES registers a private D3D11
	// texture with the WGL interop driver.
	p := &wglDXGIPresenter{hwnd: hwnd, context: context, api: a, es: es, privateInterop: es}
	defer func() {
		if err != nil {
			p.destroy()
		}
	}()
	owner := activeDXGI
	if owner == nil || owner.device.call(39) != 0 { // GetDeviceRemovedReason
		owner, err = createDXGIDevice()
		if err != nil {
			return nil, err
		}
		activeDXGI = owner
	}
	owner.users++
	p.owner = owner
	p.device, p.immediate, p.d3d = owner.device, owner.immediate, owner.library
	p.maxDimension = owner.limit
	p.swapWidth, p.swapHeight = current.GetFramebufferSize()
	if p.swapWidth <= 0 || p.swapHeight <= 0 || p.swapWidth > p.maxDimension || p.swapHeight > p.maxDimension {
		p.swapWidth, p.swapHeight = 1, 1
	}
	if err = p.initSwapChain(alpha); err != nil {
		return nil, err
	}
	p.presentMethod = p.swap.vtable[8]
	p.presentRegionMethod = p.swap.vtable[22]
	p.interop, _, _ = syscall.SyscallN(a.open, uintptr(unsafe.Pointer(p.device)))
	if p.interop == 0 {
		return nil, fmt.Errorf("wglDXOpenDeviceNV failed")
	}
	return p, nil
}

func (p *wglDXGIPresenter) current() bool {
	context, _, _ := syscall.SyscallN(p.api.currentContext)
	return context != 0 && context == p.context
}

func (p *wglDXGIPresenter) integer(name uintptr) int32 {
	// All calls belong to the owning context thread.
	p.glValue = 0
	syscall.SyscallN(p.api.getInteger, name, uintptr(unsafe.Pointer(&p.glValue)))
	return p.glValue
}

func (p *wglDXGIPresenter) freeBuffers() {
	p.lastMove = false
	p.moves = [3]image.Rectangle{}
	p.damage = gl.DamageFrame{}
	p.pending = image.Rectangle{}
	p.shift = image.Point{}
	p.queued = image.Rectangle{}
	p.retryOnly = false
	if p.object != 0 {
		syscall.SyscallN(p.api.unregister, p.interop, p.object)
		p.object = 0
	}
	if p.fbo != 0 {
		syscall.SyscallN(p.api.deleteFBO, 1, uintptr(unsafe.Pointer(&p.fbo)))
		p.fbo = 0
	}
	if p.renderbuffer != 0 {
		syscall.SyscallN(p.api.deleteRB, 1, uintptr(unsafe.Pointer(&p.renderbuffer)))
		p.renderbuffer = 0
	}
	if p.timeline != nil {
		p.timeline.destroy()
		p.timeline = nil
	}
	releaseGraphicsCOM(&p.shared)
	releaseGraphicsCOM(&p.back)
	p.width, p.height = 0, 0
	p.frameSubmitted = false
}

func (p *wglDXGIPresenter) resize(width, height int) (err error) {
	p.freeBuffers()
	if width != p.swapWidth || height != p.swapHeight {
		p.immediate.call(110) // ClearState
		p.immediate.call(111) // Flush
		result := p.swap.call(13, 2, uintptr(width), uintptr(height), 28, 0)
		if err = graphicsResult("DXGI ResizeBuffers", result); err != nil {
			return err
		}
		p.swapWidth, p.swapHeight = width, height
	}
	defer func() {
		if err != nil {
			p.freeBuffers()
		}
	}()
	// An unsupported import must not disable DXGI or leave partially
	// initialized resources behind. Try it only once per presenter on failure.
	if p.fenceAPI != nil {
		if err = p.initFencedSurface(width, height); err != nil {
			p.freeBuffers()
			p.fenceAPI = nil
		}
	}
	// The WGL fallback registers a restricted resource directly. Composition
	// and older drivers keep their private interop allocation.
	const restrictedShared = 0x2000 | 0x2 // RESTRICT_SHARED_RESOURCE | SHARED
	if p.shared == nil && !p.privateInterop && p.composition == nil {
		if err = p.initInterop(width, height, restrictedShared); err != nil {
			p.freeBuffers()
			p.privateInterop = true
		}
	}
	if p.shared == nil {
		if err = p.initInterop(width, height, 0); err != nil {
			return err
		}
	}
	result := p.swap.call(9, 0, uintptr(unsafe.Pointer(&graphicsTexture2DIID)), uintptr(unsafe.Pointer(&p.back)))
	if err = graphicsResult("DXGI GetBuffer", result); err != nil {
		return err
	}
	p.width, p.height = width, height
	return nil
}

func (p *wglDXGIPresenter) createInteropTexture(width, height int, misc uint32) error {
	texture := graphicsTextureDesc{width: uint32(width), height: uint32(height), mips: 1, arraySize: 1, format: 28, sampleCount: 1, bind: 0x28, misc: misc}
	result := p.device.call(5, uintptr(unsafe.Pointer(&texture)), 0, uintptr(unsafe.Pointer(&p.shared)))
	return graphicsResult("D3D11 CreateTexture2D", result)
}

func (p *wglDXGIPresenter) initInterop(width, height int, misc uint32) error {
	if err := p.createInteropTexture(width, height, misc); err != nil {
		return err
	}
	syscall.SyscallN(p.api.genRB, 1, uintptr(unsafe.Pointer(&p.renderbuffer)))
	syscall.SyscallN(p.api.genFBO, 1, uintptr(unsafe.Pointer(&p.fbo)))
	access := uintptr(2) // WGL_ACCESS_WRITE_DISCARD_NV for full-frame transfers
	if p.composition == nil && !p.fullOnly {
		access = 1 // WGL_ACCESS_READ_WRITE_NV preserves untouched pixels.
	}
	p.object, _, _ = syscall.SyscallN(p.api.register, p.interop, uintptr(unsafe.Pointer(p.shared)), uintptr(p.renderbuffer), 0x8d41, access)
	if p.object == 0 && access == 1 && misc == 0 {
		p.fullOnly = true
		p.object, _, _ = syscall.SyscallN(p.api.register, p.interop, uintptr(unsafe.Pointer(p.shared)), uintptr(p.renderbuffer), 0x8d41, 2)
	}
	if p.object == 0 {
		return fmt.Errorf("wglDXRegisterObjectNV failed")
	}
	locked, _, _ := syscall.SyscallN(p.api.lock, p.interop, 1, uintptr(unsafe.Pointer(&p.object)))
	if locked == 0 {
		return fmt.Errorf("wglDXLockObjectsNV failed")
	}
	read, draw := p.integer(0x8caa), p.integer(0x8ca6)
	syscall.SyscallN(p.api.bindFBO, 0x8d40, uintptr(p.fbo))
	syscall.SyscallN(p.api.attach, 0x8d40, 0x8ce0, 0x8d41, uintptr(p.renderbuffer))
	status, _, _ := syscall.SyscallN(p.api.check, 0x8d40)
	syscall.SyscallN(p.api.bindFBO, 0x8ca8, uintptr(read))
	syscall.SyscallN(p.api.bindFBO, 0x8ca9, uintptr(draw))
	unlocked, _, _ := syscall.SyscallN(p.api.unlock, p.interop, 1, uintptr(unsafe.Pointer(&p.object)))
	if unlocked == 0 {
		return fmt.Errorf("wglDXUnlockObjectsNV failed")
	}
	if status != 0x8cd5 {
		return fmt.Errorf("WGL/DXGI framebuffer incomplete: 0x%x", status)
	}
	return nil
}

func (p *wglDXGIPresenter) present(width, height int) error {
	return p.presentFrame(width, height, false)
}

func (p *wglDXGIPresenter) presentFrame(width, height int, incremental bool) error {
	dirty, shift := p.pending, p.shift
	p.pending = image.Rectangle{}
	p.shift = image.Point{}
	if p.retryOnly {
		p.retryOnly = false
		if incremental && !p.queued.Empty() && width == p.width && height == p.height {
			// The driver did not rotate the buffers. No GL work or copy
			// is needed to submit the exact same back buffer once more.
			return p.submit(p.queued, false, false)
		}
	}
	if dirty.Empty() || width <= 0 || height <= 0 {
		p.damage.Invalidate()
	}
	// Нулевые/minimized кадры не выделяют ресурсы и не заменяют последний кадр.
	if width <= 0 || height <= 0 {
		return nil
	}
	if width > p.maxDimension || height > p.maxDimension {
		return fmt.Errorf("WGL/DXGI frame %dx%d exceeds device limit %d", width, height, p.maxDimension)
	}
	if shift != (image.Point{}) && incremental && width == p.width && height == p.height {
		p.copyMove(dirty, shift)
		p.setRegion(dirty)
		return p.submit(dirty, false, true)
	}
	if !p.current() {
		return fmt.Errorf("WGL/DXGI context is not current")
	}
	if p.width != width || p.height != height {
		dirty = image.Rectangle{}
		if err := p.resize(width, height); err != nil {
			return err
		}
	}
	full := image.Rect(0, 0, width, height)
	if dirty.Empty() || !p.frameSubmitted || p.fullOnly || p.composition != nil || !dirty.In(full) {
		dirty = full
	}
	// Blit uses the OpenGL bottom-left origin. DXGI and the interop texture
	// are top-down. Restore all caller state, including non-default read FBOs.
	read, draw := p.integer(0x8caa), p.integer(0x8ca6)
	scissor, _, _ := syscall.SyscallN(p.api.isEnabled, 0x0c11)
	// Queries can drain the driver's command queue. Resolve the usual
	// default-framebuffer case before handing the texture over to GL.
	var buffer int32
	if read == 0 {
		buffer = p.integer(0x0c02)
	}
	if err := p.acquireTexture(); err != nil {
		return err
	}
	if scissor != 0 {
		syscall.SyscallN(p.api.disable, 0x0c11)
	}
	if read != 0 {
		syscall.SyscallN(p.api.bindFBO, 0x8ca8, 0)
		buffer = p.integer(0x0c02)
	}
	if buffer != 0x0405 {
		syscall.SyscallN(p.api.readBuffer, 0x0405)
	}
	syscall.SyscallN(p.api.bindFBO, 0x8ca9, uintptr(p.fbo))
	x0, y0, x1, y1 := uintptr(dirty.Min.X), uintptr(dirty.Min.Y), uintptr(dirty.Max.X), uintptr(dirty.Max.Y)
	syscall.SyscallN(p.api.blit, x0, uintptr(height)-y1, x1, uintptr(height)-y0, x0, y1, x1, y0, 0x4000, 0x2600)
	if buffer != 0x0405 {
		syscall.SyscallN(p.api.readBuffer, uintptr(buffer))
	}
	if read != 0 {
		syscall.SyscallN(p.api.bindFBO, 0x8ca8, uintptr(read))
	}
	syscall.SyscallN(p.api.bindFBO, 0x8ca9, uintptr(draw))
	if scissor != 0 {
		syscall.SyscallN(p.api.enable, 0x0c11)
	}
	if err := p.releaseTexture(); err != nil {
		return err
	}
	// If a partial presentation was busy, the next request must cover
	// both sets of writes. The shared texture contains the latest scene.
	// Limit deferral to small edits. Merging large images can cost
	// more bandwidth than completing their original presentation.
	small := dirty.Dx()*dirty.Dy() <= width*height/8
	return p.submit(dirty.Union(p.queued), true, incremental && small && p.queued.Empty())
}

func (p *wglDXGIPresenter) submit(dirty image.Rectangle, copyRegion, allowBusy bool) error {
	p.queued = image.Rectangle{}
	var result uintptr
	// A translation has already written the changed pixels into both
	// textures. For a sequence of small moves, avoid compositor-side
	// dirty-rectangle processing on each flip.
	full := image.Rect(0, 0, p.width, p.height)
	// An isolated move keeps the cheaper small region copy. Only seed
	// a sequence on compact surfaces, capping each seed at 2 MiB.
	translation := !copyRegion && allowBusy && p.timeline != nil && p.width*p.height <= 512<<10
	moved := translation && p.lastMove
	p.lastMove = translation
	if !moved {
		p.moves = [3]image.Rectangle{}
	}
	if moved || dirty == full || (p.es || p.timeline != nil) && copyRegion && dirty.Dx()*dirty.Dy() > p.width*p.height/8 {
		flags := uintptr(0)
		if moved {
			p.moves = [3]image.Rectangle{dirty, p.moves[0], p.moves[1]}
			flags = 8    // DXGI_PRESENT_DO_NOT_WAIT
			dirty = full // a busy full flip must be retried as a full flip
		} else {
			p.immediate.call2(47, uintptr(unsafe.Pointer(p.back)), uintptr(unsafe.Pointer(p.shared)))
		}
		result, _, _ = syscall.SyscallN(p.presentMethod, uintptr(unsafe.Pointer(p.swap)), 0, flags)
	} else {
		if copyRegion {
			p.copyRegion(dirty)
		}
		result = p.presentRegion(allowBusy)
	}
	if uint32(result) != 0 {
		p.lastMove = false
		p.moves = [3]image.Rectangle{}
		if allowBusy && uint32(result) == 0x887a000a { // DXGI_ERROR_WAS_STILL_DRAWING
			// Let messages through for one interval. The retry is synchronous.
			p.queued = dirty
			return nil
		}
	}
	if err := graphicsResult("DXGI Present", result); err != nil {
		p.damage.Invalidate()
		return err
	}
	if uint32(result) != 0 { // E.g. DXGI_STATUS_OCCLUDED cannot seed a visual.
		p.damage.Invalidate()
		return nil
	}
	if p.composition != nil {
		if err := p.commitComposition(); err != nil {
			return err
		}
	}
	p.frames++
	p.frameSubmitted = true
	return nil
}

// The opaque windowed FLIP_SEQUENTIAL chain has two requested buffers
// and one extra DXGI buffer. Seed each one completely. Consecutive flips
// preserve their contents, so only earlier moves can have left stale pixels.
// Restart after a different kind of draw, failed flip, resize or occlusion.
func (p *wglDXGIPresenter) copyMove(dirty image.Rectangle, shift image.Point) {
	// Copy through the back buffer to avoid overlapping reads and writes
	// to one subresource. A clean extended source lets the same copy also
	// erase trails from preceding flips, without moving any siblings.
	dst := dirty
	var repair image.Rectangle
	if !p.moves[2].Empty() {
		previous := p.moves[0].Union(p.moves[1]).Union(p.moves[2])
		if !previous.In(dirty) {
			if extended := dirty.Union(previous); p.damage.CanTranslate(extended) {
				dst = extended
			} else {
				repair = previous
			}
		}
	}
	p.copyBox(p.back, p.shared, dst.Min, dst.Sub(shift))
	p.copyBox(p.shared, p.back, dirty.Min, dirty)
	if p.lastMove && p.moves[2].Empty() {
		p.immediate.call2(47, uintptr(unsafe.Pointer(p.back)), uintptr(unsafe.Pointer(p.shared)))
	} else if !repair.Empty() {
		p.copyBox(p.back, p.shared, repair.Min, repair)
	}
}

type graphicsRegion struct {
	box    [6]uint32 // D3D11_BOX
	rect   [4]int32  // RECT
	params struct {  // DXGI_PRESENT_PARAMETERS
		count          uint32
		rects          *[4]int32
		scroll, offset uintptr
	}
}

// The dirty rectangle exactly covers the only writes to the flip buffer.
// Always copy the entire rectangle, even where it intersects an earlier one.
func (p *wglDXGIPresenter) copyRegion(r image.Rectangle) {
	p.copyBox(p.back, p.shared, r.Min, r)
	p.setRegion(r)
}

func (p *wglDXGIPresenter) copyBox(dst, src *graphicsCOM, at image.Point, r image.Rectangle) {
	g := &p.region
	g.box = [6]uint32{uint32(r.Min.X), uint32(r.Min.Y), 0, uint32(r.Max.X), uint32(r.Max.Y), 1}
	syscall.SyscallN(p.immediate.vtable[46], uintptr(unsafe.Pointer(p.immediate)), uintptr(unsafe.Pointer(dst)), 0, uintptr(at.X), uintptr(at.Y), 0, uintptr(unsafe.Pointer(src)), 0, uintptr(unsafe.Pointer(&g.box))) // CopySubresourceRegion
}

func (p *wglDXGIPresenter) setRegion(r image.Rectangle) {
	g := &p.region
	g.rect = [4]int32{int32(r.Min.X), int32(r.Min.Y), int32(r.Max.X), int32(r.Max.Y)}
	g.params.count, g.params.rects = 1, &g.rect
}

func (p *wglDXGIPresenter) presentRegion(allowBusy bool) uintptr {
	params := &p.region.params
	var flags uintptr
	if allowBusy {
		flags = 8 // DXGI_PRESENT_DO_NOT_WAIT
	}
	result, _, _ := syscall.SyscallN(p.presentRegionMethod, uintptr(unsafe.Pointer(p.swap)), 0, flags, uintptr(unsafe.Pointer(params))) // Present1
	if uint32(result) == 0x887a0001 || uint32(result) == 0x887a0004 || uint32(result) == 0x80070057 {
		// Incompatible presentation mode. The shared texture is complete.
		p.fullOnly = true
		p.damage = gl.DamageFrame{}
		p.immediate.call2(47, uintptr(unsafe.Pointer(p.back)), uintptr(unsafe.Pointer(p.shared)))
		result, _, _ = syscall.SyscallN(p.presentMethod, uintptr(unsafe.Pointer(p.swap)), 0, 0)
	}
	return result
}

func (p *wglDXGIPresenter) destroy() {
	p.destroyComposition()
	p.freeBuffers()
	if p.interop != 0 {
		syscall.SyscallN(p.api.close, p.interop)
		p.interop = 0
	}
	releaseGraphicsCOM(&p.swap)
	if p.owner != nil {
		p.owner.release()
		p.owner = nil
		p.immediate, p.device, p.d3d = nil, nil, 0
	}
}
