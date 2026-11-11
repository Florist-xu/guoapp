import AVFoundation
import AVKit
import CoreMedia
import UIKit

public final class SystemPictureInPicture: NSObject {
  public static let shared = SystemPictureInPicture()

  public static var supported: Bool { AVPictureInPictureController.isPictureInPictureSupported() }

  public var onEvent: ((String, [String: Any]) -> Void)?

  private let displayLayer = AVSampleBufferDisplayLayer()
  private let host = UIView()
  private var controller: AVPictureInPictureController?
  private var possibleObservation: NSKeyValueObservation?
  private var timeout: DispatchWorkItem?
  private var playing = false
  private var restoring = false
  private var starting: ((Bool) -> Void)?

  public func update(handle: Int, playing: Bool) {
    DispatchQueue.main.async {
      let changed = self.playing != playing
      self.playing = playing
      FrameTap.shared.targetHandle = handle
      if changed { self.controller?.invalidatePlaybackState() }
    }
  }

  public func enter(completion: @escaping (Bool) -> Void) {
    DispatchQueue.main.async {
      guard SystemPictureInPicture.supported, self.prepare() else {
        completion(false)
        return
      }
      guard let controller = self.controller, !controller.isPictureInPictureActive else {
        completion(true)
        return
      }
      self.activateAudioSession()
      self.beginFeeding()
      self.starting = completion
      self.possibleObservation = controller.observe(
        \.isPictureInPicturePossible,
        options: [.initial, .new]
      ) { [weak self] controller, _ in
        guard controller.isPictureInPicturePossible else { return }
        DispatchQueue.main.async { self?.startNow() }
      }
      let timeout = DispatchWorkItem { [weak self] in self?.finishStart(false) }
      self.timeout = timeout
      DispatchQueue.main.asyncAfter(deadline: .now() + 2, execute: timeout)
    }
  }

  public func stop() {
    DispatchQueue.main.async {
      self.controller?.stopPictureInPicture()
      self.endFeeding()
    }
  }

  private func startNow() {
    guard starting != nil, let controller else { return }
    possibleObservation = nil
    controller.startPictureInPicture()
    finishStart(true)
  }

  private func finishStart(_ started: Bool) {
    timeout?.cancel()
    timeout = nil
    possibleObservation = nil
    let completion = starting
    starting = nil
    if !started { endFeeding() }
    completion?(started)
  }

  private func prepare() -> Bool {
    if controller != nil { return true }
    guard attachHost() else { return false }
    displayLayer.videoGravity = .resizeAspect
    var timebase: CMTimebase?
    CMTimebaseCreateWithSourceClock(
      allocator: kCFAllocatorDefault,
      sourceClock: CMClockGetHostTimeClock(),
      timebaseOut: &timebase
    )
    if let timebase {
      CMTimebaseSetTime(timebase, time: CMClockGetTime(CMClockGetHostTimeClock()))
      CMTimebaseSetRate(timebase, rate: 1)
      displayLayer.controlTimebase = timebase
    }
    let source = AVPictureInPictureController.ContentSource(
      sampleBufferDisplayLayer: displayLayer,
      playbackDelegate: self
    )
    let created = AVPictureInPictureController(contentSource: source)
    created.delegate = self
    controller = created
    return true
  }

  private func attachHost() -> Bool {
    if host.superview != nil { return true }
    let window = UIApplication.shared.connectedScenes
      .compactMap { $0 as? UIWindowScene }
      .flatMap { $0.windows }
      .first { $0.isKeyWindow }
    guard let view = window?.rootViewController?.view else { return false }
    host.frame = CGRect(x: 0, y: 0, width: 2, height: 2)
    host.alpha = 0.01
    host.clipsToBounds = true
    host.isUserInteractionEnabled = false
    displayLayer.frame = host.bounds
    host.layer.addSublayer(displayLayer)
    view.addSubview(host)
    return true
  }

  private func activateAudioSession() {
    let session = AVAudioSession.sharedInstance()
    try? session.setCategory(.playback, mode: .moviePlayback)
    try? session.setActive(true)
  }

  private func beginFeeding() {
    let tap = FrameTap.shared
    if let seed = tap.snapshot(handle: tap.targetHandle) { enqueue(seed) }
    tap.onFrame = { [weak self] buffer in self?.enqueue(buffer) }
  }

  private func endFeeding() {
    FrameTap.shared.onFrame = nil
    DispatchQueue.main.async {
      self.displayLayer.flushAndRemoveImage()
    }
  }

  private func enqueue(_ buffer: CVPixelBuffer) {
    var format: CMVideoFormatDescription?
    CMVideoFormatDescriptionCreateForImageBuffer(
      allocator: kCFAllocatorDefault,
      imageBuffer: buffer,
      formatDescriptionOut: &format
    )
    guard let format else { return }
    var timing = CMSampleTimingInfo(
      duration: .invalid,
      presentationTimeStamp: CMClockGetTime(CMClockGetHostTimeClock()),
      decodeTimeStamp: .invalid
    )
    var sample: CMSampleBuffer?
    CMSampleBufferCreateReadyWithImageBuffer(
      allocator: kCFAllocatorDefault,
      imageBuffer: buffer,
      formatDescription: format,
      sampleTiming: &timing,
      sampleBufferOut: &sample
    )
    guard let sample else { return }
    if let attachments = CMSampleBufferGetSampleAttachmentsArray(sample, createIfNecessary: true),
      CFArrayGetCount(attachments) > 0
    {
      let entry = unsafeBitCast(CFArrayGetValueAtIndex(attachments, 0), to: CFMutableDictionary.self)
      CFDictionarySetValue(
        entry,
        Unmanaged.passUnretained(kCMSampleAttachmentKey_DisplayImmediately).toOpaque(),
        Unmanaged.passUnretained(kCFBooleanTrue).toOpaque()
      )
    }
    if displayLayer.status == .failed { displayLayer.flush() }
    if displayLayer.isReadyForMoreMediaData { displayLayer.enqueue(sample) }
  }
}

extension SystemPictureInPicture: AVPictureInPictureControllerDelegate {
  public func pictureInPictureControllerWillStartPictureInPicture(
    _ pictureInPictureController: AVPictureInPictureController
  ) {
    restoring = false
    onEvent?("changed", ["active": true])
  }

  public func pictureInPictureControllerDidStopPictureInPicture(
    _ pictureInPictureController: AVPictureInPictureController
  ) {
    let restored = restoring
    restoring = false
    endFeeding()
    onEvent?("changed", ["active": false])
    if !restored { onEvent?("action", ["action": "pause"]) }
  }

  public func pictureInPictureController(
    _ pictureInPictureController: AVPictureInPictureController,
    failedToStartPictureInPictureWithError error: Error
  ) {
    endFeeding()
    onEvent?("changed", ["active": false])
  }

  public func pictureInPictureController(
    _ pictureInPictureController: AVPictureInPictureController,
    restoreUserInterfaceForPictureInPictureStopWithCompletionHandler completionHandler:
      @escaping (Bool) -> Void
  ) {
    restoring = true
    completionHandler(true)
  }
}

extension SystemPictureInPicture: AVPictureInPictureSampleBufferPlaybackDelegate {
  public func pictureInPictureController(
    _ pictureInPictureController: AVPictureInPictureController,
    setPlaying playing: Bool
  ) {
    if playing == self.playing { return }
    self.playing = playing
    onEvent?("action", ["action": "toggle"])
  }

  public func pictureInPictureControllerTimeRangeForPlayback(
    _ pictureInPictureController: AVPictureInPictureController
  ) -> CMTimeRange {
    CMTimeRange(start: .negativeInfinity, duration: .positiveInfinity)
  }

  public func pictureInPictureControllerIsPlaybackPaused(
    _ pictureInPictureController: AVPictureInPictureController
  ) -> Bool {
    !playing
  }

  public func pictureInPictureController(
    _ pictureInPictureController: AVPictureInPictureController,
    didTransitionToRenderSize newRenderSize: CMVideoDimensions
  ) {}

  public func pictureInPictureController(
    _ pictureInPictureController: AVPictureInPictureController,
    skipByInterval skipInterval: CMTime,
    completion completionHandler: @escaping () -> Void
  ) {
    completionHandler()
  }
}
