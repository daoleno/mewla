import SwiftUI
import UIKit
import WidgetKit

struct MewlaEntry: TimelineEntry {
  let date: Date
  let snapshot: MewlaWidgetSnapshot
}

struct MewlaProvider: TimelineProvider {
  func placeholder(in context: Context) -> MewlaEntry {
    MewlaEntry(date: Date(), snapshot: MewlaWidgetSnapshot(state: nil, needsApp: true))
  }

  func getSnapshot(in context: Context, completion: @escaping (MewlaEntry) -> Void) {
    Task {
      completion(MewlaEntry(date: Date(), snapshot: await MewlaWidgetData.load()))
    }
  }

  func getTimeline(in context: Context, completion: @escaping (Timeline<MewlaEntry>) -> Void) {
    Task {
      let entry = MewlaEntry(date: Date(), snapshot: await MewlaWidgetData.load())
      // The app and pushes reload the timeline when a state arrives; this is the periodic floor.
      completion(Timeline(entries: [entry], policy: .after(Date().addingTimeInterval(15 * 60))))
    }
  }
}

/// The home-screen and Lock Screen widgets (option A): the small one is the summary over the one thing that
/// matters now, the medium one the summary over the tray; each row opens its Session or Work. Quiet, the cat naps; a widget that knows
/// nothing (not set up, refused, or nothing heard for 12 hours) shows the cat greyed.
struct MewlaStatusWidget: Widget {
  var body: some WidgetConfiguration {
    StaticConfiguration(kind: "MewlaStatus", provider: MewlaProvider()) { entry in
      MewlaWidgetView(snapshot: entry.snapshot)
    }
    .configurationDisplayName("Mewla")
    .description("What needs you and what is running")
    .supportedFamilies([.systemSmall, .systemMedium, .systemLarge, .accessoryCircular, .accessoryRectangular])
  }
}

private struct MewlaWidgetView: View {
  let snapshot: MewlaWidgetSnapshot
  @Environment(\.widgetFamily) private var family

  var body: some View {
    let state = snapshot.needsApp ? nil : snapshot.state
    let items = state.map(MewlaLiveView.items) ?? []
    Group {
      switch family {
      case .accessoryCircular: CircularView(focus: items.first)
      case .accessoryRectangular: RectangularView(state: state, focus: items.first)
      default:
        if let state, !items.isEmpty {
          if family == .systemSmall { FocusView(state: state, focus: items[0]) } else { TrayView(state: state, items: items, slots: family == .systemLarge ? 5 : 3) }
        } else {
          QuietView(state: state, wide: family != .systemSmall)
        }
      }
    }
    .widgetURL(items.first.map { MewlaLiveView.link($0) } ?? MewlaLiveView.link(nil))
    .containerBackground(for: .widget) {
      if family == .accessoryCircular || family == .accessoryRectangular { AccessoryWidgetBackground() } else { MewlaStyle.surface }
    }
  }
}

/// Nothing to show: the cat naps over the header's words; it is greyed with no words when the widget knows nothing.
private struct QuietView: View {
  let state: MewlaLiveState?
  let wide: Bool
  var body: some View {
    let image = Image(state == nil ? "pet-offline" : "pet-idle").resizable().scaledToFit()
    let words = state.map(MewlaLiveView.headerWords) ?? ""
    Group {
      if wide {
        HStack(spacing: 12) {
          image.frame(width: 96, height: 96)
          if !words.isEmpty { Text(words).font(.subheadline).foregroundStyle(.secondary) }
        }
      } else {
        VStack(spacing: 2) {
          image.frame(width: 88, height: 88)
          if !words.isEmpty { Text(words).font(.subheadline).foregroundStyle(.secondary) }
        }
      }
    }
    .frame(maxWidth: .infinity, maxHeight: .infinity)
  }
}

/// The small widget: the summary over the one thing that matters now.
private struct FocusView: View {
  let state: MewlaLiveState
  let focus: MewlaLiveItem
  var body: some View {
    VStack(alignment: .leading, spacing: 0) {
      HStack(alignment: .top) {
        CatMark(needs: focus.asks).frame(width: 36, height: 36)
        Spacer(minLength: 4)
        if focus.asks { NeedsTag(item: focus) }
      }
      Text(MewlaLiveView.headerWords(state)).font(.caption.weight(.semibold)).foregroundStyle(.secondary).lineLimit(1).padding(.top, 6)
      Spacer(minLength: 6)
      Text(focus.title).font(.headline).lineLimit(2)
      RowLine(item: focus, font: .footnote)
    }
    .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
  }
}

/// The medium and large widgets: the summary over the tray (three rows medium, five large). Each row has an equal
/// slot, so the gap between rows is always wider than the one inside a row; an empty slot keeps its height. The
/// summary opens the tray; each row opens its Session or Work.
private struct TrayView: View {
  let state: MewlaLiveState
  let items: [MewlaLiveItem]
  let slots: Int
  var body: some View {
    let shown = Array(items.prefix(slots))
    VStack(alignment: .leading, spacing: 0) {
      Link(destination: MewlaLiveView.trayURL) {
        HStack(spacing: 8) {
          CatMark(needs: items.first?.asks ?? false).frame(width: 24, height: 24)
          Text(MewlaLiveView.headerWords(state)).font(.footnote.weight(.semibold)).lineLimit(1)
        }
      }
      .padding(.bottom, 6)
      ForEach(shown, id: \.key) { item in
        Link(destination: MewlaLiveView.link(item)) {
          ItemRow(item: item).frame(maxHeight: .infinity)
        }
      }
      ForEach(0..<max(0, slots - shown.count), id: \.self) { _ in
        Color.clear.frame(maxHeight: .infinity)
      }
    }
    .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
  }
}

/// Lock Screen, round: the one item's mark (the system tints it), else the cat.
private struct CircularView: View {
  let focus: MewlaLiveItem?
  var body: some View {
    if let focus {
      RowMark(item: focus, size: 40)
    } else {
      CatMark(needs: false).frame(width: 30, height: 30).opacity(0.6)
    }
  }
}

/// Lock Screen, a line: the summary and the one item.
private struct RectangularView: View {
  let state: MewlaLiveState?
  let focus: MewlaLiveItem?
  var body: some View {
    VStack(alignment: .leading, spacing: 1) {
      Text(state.map(MewlaLiveView.headerWords) ?? "Mewla").font(.headline).lineLimit(1)
      if let focus {
        Text(focus.title).font(.subheadline).lineLimit(1)
        RowLine(item: focus)
      }
    }
    .frame(maxWidth: .infinity, alignment: .leading)
  }
}
