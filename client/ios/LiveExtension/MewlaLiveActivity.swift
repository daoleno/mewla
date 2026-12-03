import ActivityKit
import SwiftUI
import WidgetKit

/// The Live Activity (option A): the summary (what waits for you first) over the one thing that matters now
/// (what needs you, else what started last), the next two rows or a Work question's choices, and one tap into it.
/// The Dynamic Island's pill is the cat and the count; no clock (a stalled row says since when).
struct MewlaLiveActivity: Widget {
  var body: some WidgetConfiguration {
    ActivityConfiguration(for: MewlaLiveAttributes.self) { context in
      FocusCard(state: context.state)
        .padding(16)
        .activityBackgroundTint(MewlaStyle.surface)
        .widgetURL(MewlaLiveView.link(MewlaLiveView.focus(context.state)))
    } dynamicIsland: { context in
      let state = context.state
      let focus = MewlaLiveView.focus(state)
      let needs = focus?.asks ?? false
      return DynamicIsland {
        DynamicIslandExpandedRegion(.leading) {
          CatMark(needs: needs).frame(width: 32, height: 32).padding(.leading, 4)
        }
        DynamicIslandExpandedRegion(.center) {
          Text(MewlaLiveView.headerWords(state)).font(.headline).lineLimit(1)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        DynamicIslandExpandedRegion(.bottom) {
          if let focus {
            VStack(alignment: .leading, spacing: 8) {
              ItemRow(item: focus)
              let choices = MewlaLiveView.choices(state, focus)
              if let question = state.question, !choices.isEmpty {
                ChoiceButtons(question: question, choices: choices, fill: Color.white.opacity(0.16))
              } else {
                ForEach(MewlaLiveView.items(state).dropFirst().prefix(2), id: \.key) { ItemRow(item: $0) }
              }
            }
          }
        }
      } compactLeading: {
        CatMark(needs: needs).frame(width: 22, height: 22)
      } compactTrailing: {
        if let focus, focus.asks {
          NeedsTag(item: focus, compact: true)
        } else {
          Text("\(MewlaLiveView.runningCount(state))").font(.caption.weight(.semibold)).monospacedDigit()
        }
      } minimal: {
        CatMark(needs: needs).frame(width: 22, height: 22)
      }
      .widgetURL(MewlaLiveView.link(focus))
    }
  }
}
