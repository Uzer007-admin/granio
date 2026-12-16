//go:build windows && !wasm && !test_web_driver

package glfw

import (
	"fmt"
	"syscall"
	"unsafe"

	"github.com/Uzer007-admin/glfw/v3.5/glfw"
	"golang.org/x/sys/windows"
)

// One timeline per retained surface. Odd values hand the texture to GL,
// even values return it to D3D. Neither queue waits on a value that the
// other queue has not submitted. All calls stay on the display thread.
type frameFence struct {
	api                        *frameFenceAPI
	ctx, fence                 *graphicsCOM
	memory, texture, semaphore uint32
	layout                     uint32
	value                      uint64
}

type frameFenceAPI struct {
	genTextures, deleteTextures, bindTexture, framebufferTexture       uintptr
	createMemory, deleteMemory, memoryParameter, importMemory, storage uintptr
	genSemaphores, deleteSemaphores, importSemaphore                   uintptr
	setValue, wait, signal                                             uintptr
}

var (
	device5IID   = windows.GUID{Data1: 0x8ffde202, Data2: 0xa0e7, Data3: 0x45df, Data4: [8]byte{0x9e, 1, 0xe8, 0x37, 0x80, 0x1b, 0x5e, 0xa0}}
	context4IID  = windows.GUID{Data1: 0x917600da, Data2: 0xf58c, Data3: 0x4c33, Data4: [8]byte{0x98, 0xd8, 0x3e, 0x15, 0xb3, 0x90, 0xfa, 0x24}}
	fenceIID     = windows.GUID{Data1: 0xaffde9d1, Data2: 0x1df7, Data3: 0x4bb7, Data4: [8]byte{0x8a, 0x34, 0x0f, 0x46, 0x25, 0x1d, 0xab, 0x80}}
	resource1IID = windows.GUID{Data1: 0x30961379, Data2: 0x4609, Data3: 0x4a41, Data4: [8]byte{0x99, 0x8e, 0x54, 0xfe, 0x56, 0x7e, 0xe0, 0xc1}}
)

// The ABI below passes UINT64 as a single register. Read the actual LUID
// instead of assuming that WGL and the default DXGI adapter coincide.
func (p *wglDXGIPresenter) loadFrameFenceAPI(adapter *graphicsCOM) *frameFenceAPI {
	if unsafe.Sizeof(uintptr(0)) != 8 || !glfw.ExtensionSupported("GL_EXT_memory_object_win32") ||
		!glfw.ExtensionSupported("GL_EXT_semaphore_win32") {
		return nil
	}
	var getBytes uintptr
	a := &frameFenceAPI{}
	for _, entry := range []struct {
		name string
		out  *uintptr
	}{
		{"glGetUnsignedBytevEXT", &getBytes},
		{"glGenTextures", &a.genTextures},
		{"glDeleteTextures", &a.deleteTextures},
		{"glBindTexture", &a.bindTexture},
		{"glFramebufferTexture2D", &a.framebufferTexture},
		{"glCreateMemoryObjectsEXT", &a.createMemory},
		{"glDeleteMemoryObjectsEXT", &a.deleteMemory},
		{"glMemoryObjectParameterivEXT", &a.memoryParameter},
		{"glImportMemoryWin32HandleEXT", &a.importMemory},
		{"glTexStorageMem2DEXT", &a.storage},
		{"glGenSemaphoresEXT", &a.genSemaphores},
		{"glDeleteSemaphoresEXT", &a.deleteSemaphores},
		{"glImportSemaphoreWin32HandleEXT", &a.importSemaphore},
		{"glSemaphoreParameterui64vEXT", &a.setValue},
		{"glWaitSemaphoreEXT", &a.wait},
		{"glSignalSemaphoreEXT", &a.signal},
	} {
		addr := uintptr(glfw.GetProcAddress(entry.name))
		if addr <= 3 || addr == ^uintptr(0) {
			return nil
		}
		*entry.out = addr
	}
	var desc struct { // DXGI_ADAPTER_DESC
		description                         [128]uint16
		vendor, device, subsystem, revision uint32
		video, system, shared               uintptr
		luid                                uint64
	}
	var luid uint64
	if int32(adapter.call(8, uintptr(unsafe.Pointer(&desc)))) < 0 {
		return nil
	}
	syscall.SyscallN(getBytes, 0x9599, uintptr(unsafe.Pointer(&luid))) // GL_DEVICE_LUID_EXT
	if p.transferError("GL adapter") != nil || luid == 0 || desc.luid != luid {
		return nil
	}
	return a
}

func (p *wglDXGIPresenter) transferError(op string) error {
	if e, _, _ := syscall.SyscallN(p.api.getError); uint32(e) != 0 {
		return fmt.Errorf("%s: GL error 0x%x", op, uint32(e))
	}
	return nil
}

func (s *frameFence) destroy() {
	if s.texture != 0 {
		syscall.SyscallN(s.api.deleteTextures, 1, uintptr(unsafe.Pointer(&s.texture)))
	}
	if s.memory != 0 {
		syscall.SyscallN(s.api.deleteMemory, 1, uintptr(unsafe.Pointer(&s.memory)))
	}
	if s.semaphore != 0 {
		syscall.SyscallN(s.api.deleteSemaphores, 1, uintptr(unsafe.Pointer(&s.semaphore)))
	}
	releaseGraphicsCOM(&s.fence)
	releaseGraphicsCOM(&s.ctx)
}

// Both NT handles are unnamed, non-inheritable and local to this import.
// GL does not take ownership of them. The imported objects retain storage.
func (p *wglDXGIPresenter) initFencedSurface(width, height int) error {
	a := p.fenceAPI
	s := &frameFence{api: a, layout: 0x958d} // GL_LAYOUT_GENERAL_EXT
	p.timeline = s
	var device, res *graphicsCOM
	defer releaseGraphicsCOM(&device)
	defer releaseGraphicsCOM(&res)
	if err := graphicsResult("ID3D11Device5", p.device.call2(0, uintptr(unsafe.Pointer(&device5IID)), uintptr(unsafe.Pointer(&device)))); err != nil {
		return err
	}
	if err := graphicsResult("ID3D11DeviceContext4", p.immediate.call2(0, uintptr(unsafe.Pointer(&context4IID)), uintptr(unsafe.Pointer(&s.ctx)))); err != nil {
		return err
	}
	const sharedFence = 2
	if err := graphicsResult("CreateFence", device.call(68, 0, sharedFence, uintptr(unsafe.Pointer(&fenceIID)), uintptr(unsafe.Pointer(&s.fence)))); err != nil {
		return err
	}
	var fh, th windows.Handle
	if err := graphicsResult("fence CreateSharedHandle", s.fence.call(7, 0, windows.GENERIC_ALL, 0, uintptr(unsafe.Pointer(&fh)))); err != nil {
		return err
	}
	defer windows.CloseHandle(fh)
	syscall.SyscallN(a.genSemaphores, 1, uintptr(unsafe.Pointer(&s.semaphore)))
	syscall.SyscallN(a.importSemaphore, uintptr(s.semaphore), 0x9594, uintptr(fh)) // GL_HANDLE_TYPE_D3D12_FENCE_EXT
	if err := p.transferError("import fence"); err != nil {
		return err
	}

	const sharedNT = 0x800 | 0x2 // SHARED_NTHANDLE | SHARED, no keyed mutex
	if err := p.createInteropTexture(width, height, sharedNT); err != nil {
		return err
	}
	if err := graphicsResult("IDXGIResource1", p.shared.call2(0, uintptr(unsafe.Pointer(&resource1IID)), uintptr(unsafe.Pointer(&res)))); err != nil {
		return err
	}
	const readWrite = 0x80000000 | 1
	if err := graphicsResult("texture CreateSharedHandle", res.call(13, 0, readWrite, 0, uintptr(unsafe.Pointer(&th)))); err != nil {
		return err
	}
	defer windows.CloseHandle(th)
	syscall.SyscallN(a.createMemory, 1, uintptr(unsafe.Pointer(&s.memory)))
	dedicated := int32(1)
	syscall.SyscallN(a.memoryParameter, uintptr(s.memory), 0x9581, uintptr(unsafe.Pointer(&dedicated))) // GL_DEDICATED_MEMORY_OBJECT_EXT
	syscall.SyscallN(a.importMemory, uintptr(s.memory), 0, 0x958b, uintptr(th))                         // GL_HANDLE_TYPE_D3D11_IMAGE_EXT
	if err := p.transferError("import texture"); err != nil {
		return err
	}
	return p.attachFencedTexture(width, height)
}

func (p *wglDXGIPresenter) attachFencedTexture(width, height int) error {
	s, a := p.timeline, p.fenceAPI
	const texture2D, drawFBO = 0x0de1, 0x8ca9
	previous, draw := p.integer(0x8069), p.integer(0x8ca6)
	syscall.SyscallN(a.genTextures, 1, uintptr(unsafe.Pointer(&s.texture)))
	if s.texture == 0 {
		return fmt.Errorf("no GL texture for shared surface")
	}
	syscall.SyscallN(a.bindTexture, texture2D, uintptr(s.texture))
	syscall.SyscallN(a.storage, texture2D, 1, 0x8058, uintptr(width), uintptr(height), uintptr(s.memory), 0) // RGBA8
	syscall.SyscallN(a.bindTexture, texture2D, uintptr(previous))
	if err := p.transferError("shared texture storage"); err != nil {
		return err
	}
	syscall.SyscallN(p.api.genFBO, 1, uintptr(unsafe.Pointer(&p.fbo)))
	if p.fbo == 0 {
		return fmt.Errorf("no GL framebuffer for shared surface")
	}
	syscall.SyscallN(p.api.bindFBO, drawFBO, uintptr(p.fbo))
	syscall.SyscallN(a.framebufferTexture, drawFBO, 0x8ce0, texture2D, uintptr(s.texture), 0)
	status, _, _ := syscall.SyscallN(p.api.check, drawFBO)
	syscall.SyscallN(p.api.bindFBO, drawFBO, uintptr(draw))
	if err := p.transferError("shared framebuffer"); err != nil {
		return err
	}
	if uint32(status) != 0x8cd5 {
		return fmt.Errorf("incomplete shared framebuffer 0x%x", uint32(status))
	}
	return nil
}

// Queue a GPU-side wait. The D3D signal follows all copies, including any
// translations that ran entirely in D3D since the last GL frame.
func (p *wglDXGIPresenter) acquireTexture() error {
	s := p.timeline
	if s == nil {
		locked, _, _ := syscall.SyscallN(p.api.lock, p.interop, 1, uintptr(unsafe.Pointer(&p.object)))
		if locked == 0 {
			return fmt.Errorf("wglDXLockObjectsNV failed")
		}
		return nil
	}
	s.value++
	if err := graphicsResult("D3D11 Signal", s.ctx.call2(147, uintptr(unsafe.Pointer(s.fence)), uintptr(s.value))); err != nil {
		return err
	}
	p.immediate.call(111) // Flush submits the signal without waiting for completion.
	s.barrier(s.api.wait)
	// Check the first handoff immediately. Once the immutable import is
	// known to work, check the entire GL batch before queueing D3D Wait.
	if s.value == 1 {
		return p.transferError("GL wait")
	}
	return nil
}

func (p *wglDXGIPresenter) releaseTexture() error {
	s := p.timeline
	if s == nil {
		unlocked, _, _ := syscall.SyscallN(p.api.unlock, p.interop, 1, uintptr(unsafe.Pointer(&p.object)))
		if unlocked == 0 {
			return fmt.Errorf("wglDXUnlockObjectsNV failed")
		}
		if p.es && !p.frameSubmitted {
			return p.transferError("GLES interop transfer")
		}
		return nil
	}
	s.value++
	s.barrier(s.api.signal)
	// Never queue a D3D wait after a rejected GL signal or a failed blit.
	if err := p.transferError("GL signal"); err != nil {
		return err
	}
	return graphicsResult("D3D11 Wait", s.ctx.call2(148, uintptr(unsafe.Pointer(s.fence)), uintptr(s.value)))
}

func (s *frameFence) barrier(command uintptr) {
	const fenceValue = 0x9595 // GL_D3D12_FENCE_VALUE_EXT
	syscall.SyscallN(s.api.setValue, uintptr(s.semaphore), fenceValue, uintptr(unsafe.Pointer(&s.value)))
	syscall.SyscallN(command, uintptr(s.semaphore), 0, 0, 1, uintptr(unsafe.Pointer(&s.texture)), uintptr(unsafe.Pointer(&s.layout)))
}
