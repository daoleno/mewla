import SwiftUI
import UIKit
import WidgetKit

/// The Soft tokens (soft-final SPEC §10.1, §10.4; client/ui/theme.json). Red is only "your move".
enum MewlaStyle {
  private static func dynamic(_ light: UInt32, _ dark: UInt32) -> Color {
    Color(uiColor: UIColor { traits in
      let hex = traits.userInterfaceStyle == .dark ? dark : light
      return UIColor(red: CGFloat((hex >> 16) & 0xFF) / 255, green: CGFloat((hex >> 8) & 0xFF) / 255, blue: CGFloat(hex & 0xFF) / 255, alpha: 1)
    })
  }

  static let surface = dynamic(0xFFFFFF, 0x1C1D20)
  static let canvas = dynamic(0xF2F3F5, 0x060708)
  static let track = dynamic(0xE7E8E8, 0x3C3D3F)
  static let seal = dynamic(0xD63C2F, 0xD23E31)
  static let meter = dynamic(0x2A78D6, 0x3987E5)
  static let warn = dynamic(0xA65C00, 0xF0B03C)
  static let ok = dynamic(0x1B7F45, 0x5FCB88)
}

/// The cat the app's header shows: attentive when something waits for you, else at work.
struct CatMark: View {
  var needs: Bool
  var body: some View {
    Image(needs ? "pet-attention" : "pet-working").resizable().scaledToFit()
  }
}

/// A row's mark: the app's progress ring (client ui/kit/ProgressHalo.tsx: the track, from twelve o'clock an arc
/// as far as the Work has come, closed but for a small gap in the last stretch; never a number) in one colour,
/// the bare track for a row with no measure, or the red dot when it waits for you. No agent logo: nearly every
/// row is the same agent, so it told nothing apart (owner 2026-12-03).
struct RowMark: View {
  let item: MewlaLiveItem
  var size: CGFloat

  var body: some View {
    let stroke = max(2, size * 0.14)
    ZStack {
      if item.asks {
        Circle().fill(MewlaStyle.seal).frame(width: size * 0.6, height: size * 0.6)
      } else {
        Circle().inset(by: stroke / 2).stroke(MewlaStyle.track, lineWidth: stroke)
        if let ring = item.ring {
          Circle().inset(by: stroke / 2)
            .trim(from: 0, to: sweep(ring, stroke: stroke))
            .stroke(MewlaStyle.meter, style: StrokeStyle(lineWidth: stroke, lineCap: .round))
            .rotationEffect(.degrees(-90))
        }
      }
    }
    .frame(width: size, height: size)
    .accessibilityHidden(true)
  }

  private func sweep(_ ring: MewlaLiveRing, stroke: CGFloat) -> CGFloat {
    let radius = (size - stroke) / 2
    return ring.isLast ? 1 - (stroke * 1.6 / radius) / (2 * .pi) : ring.fraction
  }
}

/// A row's second line: what it asks or does; a stalled one, since when it has been quiet, in the warning colour.
struct RowLine: View {
  let item: MewlaLiveItem
  var font: Font = .caption
  var lines = 1
  var body: some View {
    let text = MewlaLiveView.line(item)
    if !text.isEmpty {
      Text(text).font(font).lineLimit(lines)
        .foregroundStyle(item.stalled ? AnyShapeStyle(MewlaStyle.warn) : item.asks ? AnyShapeStyle(HierarchicalShapeStyle.primary) : AnyShapeStyle(HierarchicalShapeStyle.secondary))
    }
  }
}

/// The red tag a request carries, as the tray's: "Answer" or "Approve".
struct NeedsTag: View {
  let item: MewlaLiveItem
  var compact = false
  var body: some View {
    Text(MewlaLiveView.tag(item))
      .font(compact ? .caption2.weight(.semibold) : .footnote.weight(.semibold))
      .foregroundStyle(.white)
      .padding(.horizontal, compact ? 7 : 10)
      .padding(.vertical, compact ? 3 : 5)
      .background(Capsule().fill(MewlaStyle.seal))
  }
}

/// One row as the tray has it: its mark, its card's title and line, the red tag when it waits for you; no clock.
struct ItemRow: View {
  let item: MewlaLiveItem
  var body: some View {
    HStack(spacing: 10) {
      RowMark(item: item, size: 14)
      VStack(alignment: .leading, spacing: 0) {
        Text(item.title).font(.subheadline.weight(.semibold)).lineLimit(1)
        RowLine(item: item)
      }
      .frame(maxWidth: .infinity, alignment: .leading)
      if item.asks { NeedsTag(item: item, compact: true) }
    }
  }
}

/// A Work question's choices: each opens the app on that answer, which sends it once. Brain does not rank them.
struct ChoiceButtons: View {
  let question: MewlaLiveQuestion
  let choices: [String]
  var fill: Color = Color.primary.opacity(0.12)
  var body: some View {
    HStack(spacing: 8) {
      ForEach(Array(choices.enumerated()), id: \.offset) { index, choice in
        Link(destination: MewlaLiveView.answerURL(question, choice: index)) {
          Text(choice)
            .font(.subheadline.weight(.semibold))
            .lineLimit(1)
            .frame(maxWidth: .infinity)
            .padding(.vertical, 10)
            .background(Capsule().fill(fill))
        }
        .buttonStyle(.plain)
      }
    }
  }
}

/// The summary over the one thing that matters now (option A): the Lock Screen card, and the Dynamic Island's
/// expanded body. A Work question's choices answer it; else the next two rows follow.
struct FocusCard: View {
  let state: MewlaLiveState

  var body: some View {
    let items = MewlaLiveView.items(state)
    if let focus = items.first {
      VStack(alignment: .leading, spacing: 10) {
        HStack(spacing: 8) {
          CatMark(needs: focus.asks).frame(width: 24, height: 24)
          Text(MewlaLiveView.headerWords(state)).font(.footnote.weight(.semibold)).lineLimit(1)
        }
        ItemRow(item: focus)
        let choices = MewlaLiveView.choices(state, focus)
        if let question = state.question, !choices.isEmpty {
          ChoiceButtons(question: question, choices: choices)
        } else {
          ForEach(items.dropFirst().prefix(2), id: \.key) { ItemRow(item: $0) }
        }
      }
    }
  }
}
