import { Text, View } from "nsh";
import { COVER, lineHeight, PAPER, subjectOf, type CoverFit, type CoverLine, type Design } from "../../core/feed/cover";
import type { FeedCover } from "../../core/feed/feed";

const alpha = (hex: string, part: number) => `${hex}${Math.round(part * 255).toString(16).padStart(2, "0")}`;
const RULE = 18;
/** Ruled paper: thin lines both ways. */
const RULES = `repeating-linear-gradient(to bottom, ${PAPER.line} 0px, ${PAPER.line} 1px, transparent 1px, transparent ${RULE}px), repeating-linear-gradient(to right, ${PAPER.line} 0px, ${PAPER.line} 1px, transparent 1px, transparent ${RULE}px)`;

/** How each design sets its words: `start` from the top, or in the middle of what the drawing leaves. */
const SET: Record<Design, { deep?: boolean; paper?: boolean; middle?: boolean }> = {
  paper: { paper: true, middle: true }, tint: {}, poster: { deep: true }, grid: { paper: true, middle: true }, number: {},
};

/**
 * The cover of a card that has no picture to show (core/feed/cover.ts): its hook in large type on paper, a pale or a deep ground,
 * the word that carries it stressed, a small drawing at its foot. It looks the same in light and dark, as a photograph does. Its
 * words are in the card's title and in what is read out, so the type keeps its size when the system's grows.
 */
export function Cover(props: { cover: () => FeedCover; fit: () => CoverFit; quiet?: () => boolean }) {
  const design = () => props.fit().design;
  const subject = () => subjectOf(props.cover());
  const inks = () => (SET[design()].deep ? subject().deep : subject().tint);
  const ground = () => (SET[design()].paper ? PAPER.ground : inks().ground);
  const ink = () => (SET[design()].paper ? PAPER.ink : inks().ink);
  const drawing = () => props.fit().emoji;
  return (
    <View class="h-full w-full overflow-hidden" accessibilityElementsHidden style={{ backgroundColor: ground(), backgroundImage: design() === "grid" ? RULES : design() === "poster" ? `radial-gradient(circle at 85% 100%, ${alpha(inks().accent, 0.26)}, transparent 60%)` : undefined }}>
      <If when={design() === "paper"}>
        <Mark text={subject().mark} size={150} style={{ end: -18, top: -34, transform: [{ rotate: "14deg" }] }} />
        <Mark text={subject().mark} size={110} style={{ start: -22, bottom: -26, transform: [{ rotate: "-18deg" }] }} />
      </If>
      <If when={props.cover().emoji}>
        <Text allowFontScaling={false} class="absolute" style={{ fontSize: drawing(), lineHeight: Math.round(drawing() * 1.2), ...(design() === "tint" ? { end: -Math.round(drawing() * 0.13), bottom: -Math.round(drawing() * 0.16), transform: [{ rotate: "-8deg" }] } : { end: 11, bottom: 7, transform: [{ rotate: design() === "grid" ? "6deg" : "0deg" }] }) }}>{props.cover().emoji}</Text>
      </If>
      <If when={design() === "poster"}><View class="absolute" style={{ start: COVER.pad, bottom: 20, width: 24, height: 2, backgroundColor: inks().accent }} /></If>
      <View class={`flex-1 ${SET[design()].middle ? "justify-center" : "justify-start"}`} style={{ paddingHorizontal: COVER.pad, paddingTop: COVER.pad, paddingBottom: SET[design()].middle ? (props.cover().emoji ? COVER.pad + drawing() * 0.75 : COVER.pad) : 0 }}>
        <Each of={props.fit().lines} key={(_, index) => index}>{(line) => <Line line={line} design={design} ink={ink} accent={() => inks().accent} />}</Each>
      </View>
    </View>
  );
}

const Mark = (props: { text: string; size: number; style: object }) => (
  <Text allowFontScaling={false} class="absolute font-extrabold" style={{ fontSize: props.size, lineHeight: Math.round(props.size * 1.2), color: PAPER.ink, opacity: 0.045, ...props.style }}>{props.text}</Text>
);

/** One line, its stressed words marked as the design does it: a stroke under them, a marker over them, or their colour. */
function Line(props: { line: () => CoverLine; design: () => Design; ink: () => string; accent: () => string }) {
  const type = (color: string) => ({ fontSize: props.line().size, lineHeight: lineHeight(props.line()), color, numberOfLines: 1, flexShrink: 0 });
  /** The space beside the stressed words: a system drops one that ends a text of its own. */
  const gap = (there: boolean) => (there ? Math.round(props.line().size * 0.27) : 0);
  const coloured = () => props.design() !== "tint" && props.design() !== "grid";
  const under = () => (props.design() === "tint" ? `linear-gradient(to bottom, transparent 64%, ${alpha(props.accent(), 0.32)} 64%, ${alpha(props.accent(), 0.32)} 92%, transparent 92%)` : props.design() === "grid" ? `linear-gradient(to bottom, transparent 12%, ${alpha(props.accent(), 0.28)} 12%, ${alpha(props.accent(), 0.28)} 90%, transparent 90%)` : undefined);
  return (
    <View class="flex-row">
      <If when={props.line().before}><Text allowFontScaling={false} class="font-bold" style={type(props.ink())}>{props.line().before.trimEnd()}</Text></If>
      <If when={props.line().stress}><View style={{ backgroundImage: under(), flexShrink: 0, marginStart: gap(/\s$/.test(props.line().before)), marginEnd: gap(/^\s/.test(props.line().after)) }}><Text allowFontScaling={false} class="font-extrabold" style={type(coloured() ? props.accent() : props.ink())}>{props.line().stress}</Text></View></If>
      <If when={props.line().after}><Text allowFontScaling={false} class="font-bold" style={type(props.ink())}>{props.line().after.trimStart()}</Text></If>
    </View>
  );
}
