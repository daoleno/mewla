import { TextView } from "nsh/base";
import { createReplyLinks } from "./chatFileLinks";
import { TextSelects } from "./hold/blocks";
import { openChatLink, type ChatFiles } from "./links";
import { SELECTION } from "./TimelineRows";

/** What words need to link the paths and URLs they name: Markdown with the files as links, and what a pressed link does. */
export interface TextLinks {
  /** A link pressed in the words. */
  openLink(url: string): void;
  /** The words as Markdown with the files they name as links (chat/chatFileLinks.ts). */
  linkify(body: string): string;
}

/**
 * Words (a decision's question, an outcome, a Process line, a report) as Chat reads a reply: a path or URL in them is a
 * link that opens as one in a reply does (an absolute path and a path of the Session's computer preview, a web address
 * opens in the browser, `chat/links.ts`).
 */
export function LinkedText(props: { text: string; links: TextLinks; class?: string; testID?: string }) {
  const selects = TextSelects();
  return (
    <TextView testID={props.testID} markdown={props.links.linkify(props.text)} selectable={selects()} class={`${props.class ?? ""} ${SELECTION}`}
      onLinkPress={(event) => props.links.openLink(event.url)} />
  );
}

/** The links of words said by the Session `files` names: its computer's paths, as a Chat reply's. Made once per place the words are shown. */
export function chatTextLinks(files: ChatFiles): TextLinks {
  const linked = createReplyLinks(files.identity);
  return { linkify: (body) => linked(body, false), openLink: (url) => openChatLink(url, files) };
}
