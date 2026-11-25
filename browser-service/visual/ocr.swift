// macOS Vision OCR: prints JSON [{text, conf, x, y, w, h}] with coordinates normalised to [0,1], origin top-left.
import Foundation
import Vision
import AppKit

let args = CommandLine.arguments
guard args.count >= 2, let img = NSImage(contentsOfFile: args[1]),
      let cg = img.cgImage(forProposedRect: nil, context: nil, hints: nil) else {
  FileHandle.standardError.write("usage: apex-ocr <image.png> [langs]\n".data(using: .utf8)!)
  exit(2)
}
let req = VNRecognizeTextRequest()
req.recognitionLevel = .accurate
req.usesLanguageCorrection = false
if args.count >= 3 { req.recognitionLanguages = args[2].split(separator: ",").map(String.init) }
let handler = VNImageRequestHandler(cgImage: cg, options: [:])
do { try handler.perform([req]) } catch { print("[]"); exit(0) }
var out: [[String: Any]] = []
for obs in req.results ?? [] {
  guard let cand = obs.topCandidates(1).first else { continue }
  let b = obs.boundingBox
  out.append(["text": cand.string, "conf": cand.confidence, "x": b.minX, "y": 1 - b.maxY, "w": b.width, "h": b.height])
}
let data = try! JSONSerialization.data(withJSONObject: out)
print(String(data: data, encoding: .utf8)!)
