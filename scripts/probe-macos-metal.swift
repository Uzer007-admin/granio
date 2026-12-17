import Foundation
import Metal

// Контрольная проба Metal независима от контекста OpenGL окна Granio.
let devices = MTLCopyAllDevices()
print("Metal devices: \(devices.map { $0.name })")
guard let device = MTLCreateSystemDefaultDevice() ?? devices.first else {
    print("METAL=unavailable")
    exit(0)
}

let descriptor = MTLTextureDescriptor.texture2DDescriptor(
    pixelFormat: .rgba8Unorm, width: 4, height: 4, mipmapped: false)
descriptor.storageMode = .shared
descriptor.usage = .renderTarget
guard let texture = device.makeTexture(descriptor: descriptor),
      let queue = device.makeCommandQueue(),
      let command = queue.makeCommandBuffer() else {
    fatalError("Не удалось создать ресурсы Metal")
}
let pass = MTLRenderPassDescriptor()
let target = pass.colorAttachments[0]!
target.texture = texture
target.loadAction = .clear
target.storeAction = .store
target.clearColor = MTLClearColorMake(1, 0, 1, 1)
guard let encoder = command.makeRenderCommandEncoder(descriptor: pass) else {
    fatalError("Не удалось начать отрисовку Metal")
}
encoder.endEncoding()
command.commit()
command.waitUntilCompleted()
guard command.status == .completed else {
    fatalError("Ошибка Metal: \(String(describing: command.error))")
}
var pixel: [UInt8] = [0, 0, 0, 0]
pixel.withUnsafeMutableBytes { bytes in
    texture.getBytes(bytes.baseAddress!, bytesPerRow: 4,
                     from: MTLRegionMake2D(2, 2, 1, 1), mipmapLevel: 0)
}
precondition(pixel == [255, 0, 255, 255], "Некорректный пиксель Metal")
print("METAL=rendered device=\(device.name) pixel=\(pixel)")
