import CoreVideo
import Foundation
import UIKit

public final class FrameTap {
  public static let shared = FrameTap()

  public var onFrame: ((CVPixelBuffer) -> Void)?
  public var targetHandle: Int = 0

  private let lock = NSLock()
  private var latest: [Int: CVPixelBuffer] = [:]
  private var background = false

  private init() {
    let center = NotificationCenter.default
    center.addObserver(forName: UIApplication.didEnterBackgroundNotification, object: nil, queue: nil) {
      [weak self] _ in self?.setBackground(true)
    }
    center.addObserver(forName: UIApplication.willEnterForegroundNotification, object: nil, queue: nil) {
      [weak self] _ in self?.setBackground(false)
    }
  }

  private func setBackground(_ value: Bool) {
    lock.lock()
    background = value
    lock.unlock()
  }

  var rendersNothing: Bool {
    lock.lock()
    defer { lock.unlock() }
    return background && onFrame == nil
  }

  func unregister(_ handle: Int) {
    lock.lock()
    latest[handle] = nil
    lock.unlock()
  }

  func wants(_ handle: Int) -> Bool {
    lock.lock()
    defer { lock.unlock() }
    return onFrame != nil && handle == targetHandle
  }

  func remember(_ buffer: CVPixelBuffer, handle: Int) {
    lock.lock()
    latest[handle] = buffer
    lock.unlock()
  }

  func offer(_ buffer: CVPixelBuffer) {
    lock.lock()
    let callback = onFrame
    lock.unlock()
    guard let callback, let copy = FrameTap.copy(buffer) else { return }
    callback(copy)
  }

  public func snapshot(handle: Int) -> CVPixelBuffer? {
    lock.lock()
    let buffer = latest[handle]
    lock.unlock()
    guard let buffer else { return nil }
    return FrameTap.copy(buffer)
  }

  static func copy(_ source: CVPixelBuffer) -> CVPixelBuffer? {
    let width = CVPixelBufferGetWidth(source)
    let height = CVPixelBufferGetHeight(source)
    var created: CVPixelBuffer?
    let attributes: [String: Any] = [kCVPixelBufferIOSurfacePropertiesKey as String: [String: Any]()]
    guard
      CVPixelBufferCreate(
        kCFAllocatorDefault,
        width,
        height,
        CVPixelBufferGetPixelFormatType(source),
        attributes as CFDictionary,
        &created
      ) == kCVReturnSuccess,
      let target = created
    else { return nil }
    CVPixelBufferLockBaseAddress(source, .readOnly)
    CVPixelBufferLockBaseAddress(target, [])
    defer {
      CVPixelBufferUnlockBaseAddress(target, [])
      CVPixelBufferUnlockBaseAddress(source, .readOnly)
    }
    guard let from = CVPixelBufferGetBaseAddress(source),
      let to = CVPixelBufferGetBaseAddress(target)
    else { return nil }
    let fromStride = CVPixelBufferGetBytesPerRow(source)
    let toStride = CVPixelBufferGetBytesPerRow(target)
    let count = min(fromStride, toStride)
    for row in 0..<height {
      memcpy(to + row * toStride, from + row * fromStride, count)
    }
    return target
  }
}
