import { describe, expect, test } from "bun:test";
import type { ProviderActivity } from "./conversation";
import { mergePendingUserMessagesIntoTimeline } from "../timeline/model";
import { projectTimeline } from "../timeline/projectTimeline";
import { deltaPayload } from "./subscription";

import {
  interfaceChatThreadReducer,
  interfaceConversationStreamErrorMessage,
  type PendingUserMessage,
} from "./thread";

function pending(
  overrides: Partial<PendingUserMessage> = {},
): PendingUserMessage {
  return {
    id: "pending-a",
    body: "hello",
    sentText: "hello",
    attachments: [],
    createdAt: "2026-07-17T10:00:00.000Z",
    lifecycle: "pending",
    dispatchRequestId: "request-a",
    dispatchAttemptOrder: 1,
    createdAfterMaxSeq: 3,
    createdAfterEventIds: ["history"],
    ...overrides,
  };
}

function state(
  pendingUserMessages: PendingUserMessage[],
): Parameters<typeof interfaceChatThreadReducer>[0] {
  return {
    cacheKey: "server-a:agent:agent-a",
    conversation: null,
    loading: false,
    error: null,
    pendingUserMessages,
    turnFocusAnchorAliases: new Map(),
    streamCursor: { revision: 7, generation: 1 },
    awaitingSnapshot: false,
    resyncToken: 0,
  };
}

function activity(
  status: ProviderActivity["status"] = "running",
): ProviderActivity {
  return {
    id: "provider-activity-a",
    status,
    started_at: "2026-07-17T10:00:00.000Z",
    ...(status === "running" ? {} : { settled_at: "2026-07-17T10:00:02.000Z" }),
  };
}

function streamingState(currentActivity?: ProviderActivity) {
  return {
    ...state([]),
    conversation: {
      available: true,
      session_id: "thread-a",
      activity: currentActivity,
      events: [],
    },
    streamCursor: {
      requestId: "stream-a",
      conversationId: "thread-a",
      revision: 7,
      generation: 1,
    },
  };
}

describe("process-local Chat reducer", () => {
  test("uses provider-neutral copy when a stream error has no message", () => {
    expect(interfaceConversationStreamErrorMessage(new Error(""))).toBe(
      "Could not stream this conversation.",
    );
    expect(
      interfaceConversationStreamErrorMessage(
        new Error("Provider supplied detail"),
      ),
    ).toBe("Provider supplied detail");
  });

  test("retains every live local row without destructive count truncation", () => {
    const existing = Array.from({ length: 15 }, (_, index) =>
      pending({ id: `pending-${index}` }),
    );
    const current = state(existing);
    const next = interfaceChatThreadReducer(current, {
      type: "add_pending_user_message",
      message: {
        id: "pending-15",
        body: "new",
        sentText: "new",
        attachments: [],
        createdAt: "2026-07-17T10:00:15.000Z",
        lifecycle: "pending",
        dispatchRequestId: "request-15",
      },
    });
    expect(next.pendingUserMessages.map((message) => message.id)).toEqual([
      ...existing.map((message) => message.id),
      "pending-15",
    ]);
    expect(next.turnFocusAnchorAliases).toBe(current.turnFocusAnchorAliases);
  });

  test("the reducer captures the latest provider boundary for a new local row", () => {
    const current = {
      ...state([]),
      conversation: {
        available: true,
        events: [
          { id: "provider-1", seq: 3, kind: "assistant_message" as const },
          { id: "provider-2", seq: 5, kind: "user_message" as const },
        ],
      },
    };
    const next = interfaceChatThreadReducer(current, {
      type: "add_pending_user_message",
      message: {
        id: "pending-new",
        body: "new",
        sentText: "new",
        attachments: [],
        createdAt: "2026-07-17T10:00:01.000Z",
        lifecycle: "pending",
        dispatchRequestId: "request-new",
      },
    });
    expect(next.pendingUserMessages[0]).toMatchObject({
      id: "pending-new",
      createdAfterMaxSeq: 5,
      createdAfterEventIds: ["provider-1", "provider-2"],
    });
  });

  test("connection loss and a same-key snapshot without an echo preserve uncertain local truth", () => {
    const providerFocused = {
      id: "provider-focused",
      seq: 4,
      kind: "user_message" as const,
      body: "already canonical",
    };
    const localRows = [
      pending({
        dispatchAttemptOrder: 3,
        createdAfterMaxSeq: 4,
        createdAfterEventIds: ["provider-focused"],
      }),
    ];
    const aliases = new Map([["provider-focused", "pending-focused"]]);
    const disconnected = interfaceChatThreadReducer(
      {
        ...streamingState(),
        conversation: {
          ...streamingState().conversation!,
          events: [providerFocused],
        },
        pendingUserMessages: localRows,
        turnFocusAnchorAliases: aliases,
      },
      { type: "stream_error", error: "connection_closed", generation: 1 },
    );
    const restarted = interfaceChatThreadReducer(disconnected, {
      type: "stream_start",
      generation: 2,
    });

    expect(restarted.pendingUserMessages).toBe(localRows);
    expect(restarted.turnFocusAnchorAliases).toBe(aliases);
    expect(restarted.error).toBeNull();
    expect(restarted.streamCursor).toEqual({
      conversationId: "thread-a",
      revision: 0,
      generation: 2,
    });

    const accepted = interfaceChatThreadReducer(restarted, {
      type: "snapshot",
      generation: 2,
      payload: {
        request_id: "stream-b",
        conversation_id: "thread-a",
        revision: 8,
        conversation: {
          available: true,
          session_id: "thread-a",
          events: [
            providerFocused,
            {
              id: "provider-assistant",
              seq: 10,
              kind: "assistant_message",
              body: "still no provider echo",
            },
          ],
        },
      },
    });

    expect(accepted.pendingUserMessages.map((message) => message.id)).toEqual([
      "pending-a",
    ]);
    expect(accepted.pendingUserMessages[0]).toBe(localRows[0]);
    expect(accepted.turnFocusAnchorAliases).toBe(aliases);
  });

  test("connection loss and a same-key snapshot reconcile the eventual provider echo", () => {
    const localRows = [pending()];
    const disconnected = interfaceChatThreadReducer(
      {
        ...streamingState(),
        pendingUserMessages: localRows,
      },
      { type: "stream_error", error: "connection_closed", generation: 1 },
    );
    const restarted = interfaceChatThreadReducer(disconnected, {
      type: "stream_start",
      generation: 2,
    });
    expect(restarted.pendingUserMessages).toBe(localRows);

    const accepted = interfaceChatThreadReducer(restarted, {
      type: "snapshot",
      generation: 2,
      payload: {
        request_id: "stream-b",
        conversation_id: "thread-a",
        revision: 8,
        conversation: {
          available: true,
          session_id: "thread-a",
          events: [
            {
              id: "provider-echo-a",
              seq: 11,
              kind: "user_message",
              body: "provider canonical body",
            },
          ],
        },
      },
    });

    expect(accepted.pendingUserMessages).toEqual([]);
    expect([...accepted.turnFocusAnchorAliases]).toEqual([
      ["provider-echo-a", "pending-a"],
    ]);
    expect(accepted.conversation?.events[0]).toMatchObject({
      id: "provider-echo-a",
      body: "provider canonical body",
    });
  });

  test("the first accepted different-conversation snapshot clears local projections", () => {
    const providerFocused = {
      id: "provider-focused",
      seq: 4,
      kind: "user_message" as const,
      body: "already canonical",
    };
    const localRows = [
      pending({
        dispatchAttemptOrder: 3,
        createdAfterMaxSeq: 4,
        createdAfterEventIds: ["provider-focused"],
      }),
    ];
    const aliases = new Map([["provider-focused", "pending-focused"]]);
    const disconnected = interfaceChatThreadReducer(
      {
        ...streamingState(),
        conversation: {
          ...streamingState().conversation!,
          events: [providerFocused],
        },
        pendingUserMessages: localRows,
        turnFocusAnchorAliases: aliases,
      },
      { type: "stream_error", error: "connection_closed", generation: 1 },
    );
    const restarted = interfaceChatThreadReducer(disconnected, {
      type: "stream_start",
      generation: 2,
    });
    expect(restarted.pendingUserMessages).toBe(localRows);
    expect(restarted.turnFocusAnchorAliases).toBe(aliases);

    const accepted = interfaceChatThreadReducer(restarted, {
      type: "snapshot",
      generation: 2,
      payload: {
        request_id: "stream-b",
        conversation_id: "thread-b",
        revision: 1,
        conversation: {
          available: true,
          session_id: "thread-b",
          events: [],
        },
      },
    });

    expect(accepted.pendingUserMessages).toEqual([]);
    expect(accepted.turnFocusAnchorAliases.size).toBe(0);
    expect(accepted.conversation?.session_id).toBe("thread-b");
  });

  test("the first subscription does not erase a row sent before effects ran", () => {
    const current = {
      ...state([pending()]),
      streamCursor: { revision: 0 },
    };
    const next = interfaceChatThreadReducer(current, {
      type: "stream_start",
      generation: 1,
    });
    expect(next.pendingUserMessages).toBe(current.pendingUserMessages);
  });

  test("a key round trip starts clean instead of restoring an old provider projection", () => {
    const acceptedA = interfaceChatThreadReducer(streamingState(), {
      type: "snapshot",
      generation: 1,
      payload: {
        request_id: "stream-a",
        conversation_id: "thread-a",
        revision: 8,
        conversation: {
          available: true,
          session_id: "thread-a",
          activity: activity(),
          events: [
            {
              id: "provider-event-a",
              seq: 1,
              kind: "assistant_message",
              body: "old provider output",
            },
          ],
        },
      },
    });
    expect(acceptedA.conversation).toMatchObject({
      session_id: "thread-a",
      activity: activity(),
      events: [{ id: "provider-event-a" }],
    });

    const keyB = interfaceChatThreadReducer(
      {
        ...acceptedA,
        turnFocusAnchorAliases: new Map([["provider-user-a", "pending-a"]]),
      },
      {
        type: "cache_key_changed",
        cacheKey: "server-a:agent:agent-b",
      },
    );
    expect(keyB.turnFocusAnchorAliases.size).toBe(0);
    const returnedA = interfaceChatThreadReducer(keyB, {
      type: "cache_key_changed",
      cacheKey: "server-a:agent:agent-a",
    });

    expect(returnedA).toMatchObject({
      cacheKey: "server-a:agent:agent-a",
      conversation: null,
      loading: true,
      error: null,
      pendingUserMessages: [],
      awaitingSnapshot: false,
      resyncToken: 0,
    });
    expect(returnedA.conversation?.events).toBeUndefined();
    expect(returnedA.conversation?.session_id).toBeUndefined();
    expect(returnedA.conversation?.activity).toBeUndefined();
    expect(returnedA.streamCursor).toEqual({ revision: 0 });
  });

  test("a same-key stream restart preserves the mounted conversation and Activity", () => {
    const accepted = interfaceChatThreadReducer(streamingState(), {
      type: "snapshot",
      generation: 1,
      payload: {
        request_id: "stream-a",
        conversation_id: "thread-a",
        revision: 8,
        conversation: {
          available: true,
          session_id: "thread-a",
          activity: activity(),
          events: [
            {
              id: "provider-event-a",
              seq: 1,
              kind: "assistant_message",
              body: "current provider output",
            },
          ],
        },
      },
    });

    const restarted = interfaceChatThreadReducer(accepted, {
      type: "stream_start",
      generation: 2,
    });

    expect(restarted.cacheKey).toBe(accepted.cacheKey);
    expect(restarted.conversation).toBe(accepted.conversation);
    expect(restarted.conversation?.activity).toBe(
      accepted.conversation?.activity,
    );
    expect(restarted.loading).toBe(false);
    expect(restarted.awaitingSnapshot).toBe(true);
    expect(restarted.streamCursor).toEqual({
      conversationId: "thread-a",
      revision: 0,
      generation: 2,
    });
  });

  test("a stale failure cannot overwrite the reducer's current attempt", () => {
    const current = state([pending({ dispatchRequestId: "request-current" })]);
    const stale = interfaceChatThreadReducer(current, {
      type: "settle_pending_user_message",
      id: "pending-a",
      settlement: {
        kind: "reject",
        requestId: "request-previous",
        code: "old_failure",
        message: "old attempt",
      },
    });
    expect(stale).toBe(current);

    const failed = interfaceChatThreadReducer(current, {
      type: "settle_pending_user_message",
      id: "pending-a",
      settlement: {
        kind: "reject",
        requestId: "request-current",
        code: "send_input_failed",
        message: "provider refused input",
      },
    });
    expect(failed.pendingUserMessages[0]).toMatchObject({
      lifecycle: "failed",
      dispatchRequestId: "request-current",
      failureMessage: "provider refused input",
    });
  });

  test("manual retry updates one row in place as a fresh attempt", () => {
    const rows = [
      pending({
        id: "first",
        lifecycle: "failed",
        dispatchAttemptOrder: 1,
      }),
      pending({
        id: "second",
        lifecycle: "failed",
        dispatchAttemptOrder: 2,
      }),
    ];
    const next = interfaceChatThreadReducer(state(rows), {
      type: "begin_pending_user_message_attempt",
      id: "first",
      requestId: "request-new",
    });
    expect(next.pendingUserMessages.map((message) => message.id)).toEqual([
      "first",
      "second",
    ]);
    expect(next.pendingUserMessages[0]).toMatchObject({
      lifecycle: "pending",
      dispatchRequestId: "request-new",
      dispatchAttemptOrder: 3,
    });
    expect(next.pendingUserMessages[1]).toBe(rows[1]);
  });

  test("two failed Continue rows do not capture a fresh Brain request", () => {
    const failedRows = [
      pending({
        id: "continue-first",
        body: "Continue",
        sentText: "Continue",
        lifecycle: "failed",
        dispatchRequestId: "delegated-request-first",
        failureCode: "send_input_failed",
      }),
      pending({
        id: "continue-second",
        body: "Continue",
        sentText: "Continue",
        lifecycle: "failed",
        dispatchRequestId: "delegated-request-second",
        failureCode: "send_input_failed",
      }),
    ];
    const next = interfaceChatThreadReducer(state(failedRows), {
      type: "add_pending_user_message",
      message: {
        id: "brain-fresh",
        body: "New Brain message",
        sentText: "New Brain message",
        attachments: [],
        createdAt: "2026-07-17T10:00:03.000Z",
        lifecycle: "pending",
        dispatchRequestId: "brain-host-request-fresh",
      },
    });

    expect(next.pendingUserMessages).toHaveLength(3);
    expect(next.pendingUserMessages.slice(0, 2)).toEqual(failedRows);
    expect(next.pendingUserMessages[2]).toMatchObject({
      id: "brain-fresh",
      lifecycle: "pending",
      dispatchRequestId: "brain-host-request-fresh",
    });
    expect(
      next.pendingUserMessages.map((message) => message.dispatchRequestId),
    ).toEqual([
      "delegated-request-first",
      "delegated-request-second",
      "brain-host-request-fresh",
    ]);
  });

  test("a successful new row bounds aliases while Retry preserves the current one", () => {
    const aliased = {
      ...state([pending({ lifecycle: "failed" })]),
      turnFocusAnchorAliases: new Map([
        ["provider-current", "pending-current"],
      ]),
    };
    const retried = interfaceChatThreadReducer(aliased, {
      type: "begin_pending_user_message_attempt",
      id: "pending-a",
      requestId: "request-retry",
    });
    expect(retried.turnFocusAnchorAliases).toBe(aliased.turnFocusAnchorAliases);

    const superseded = interfaceChatThreadReducer(retried, {
      type: "add_pending_user_message",
      message: {
        id: "pending-new",
        body: "new",
        sentText: "new",
        attachments: [],
        createdAt: "2026-07-17T10:00:02.000Z",
        lifecycle: "pending",
        dispatchRequestId: "request-new",
      },
    });
    expect(superseded.turnFocusAnchorAliases.size).toBe(0);
  });

  test("provider echo reconciliation retains only a causal presentation alias", () => {
    const current = {
      ...streamingState(),
      pendingUserMessages: [pending()],
    };
    const next = interfaceChatThreadReducer(current, {
      type: "snapshot",
      generation: 1,
      payload: {
        request_id: "stream-a",
        conversation_id: "thread-a",
        revision: 8,
        conversation: {
          available: true,
          session_id: "thread-a",
          events: [
            {
              id: "provider-echo-a",
              seq: 11,
              kind: "user_message",
              body: "provider canonical body",
            },
          ],
        },
      },
    });

    expect(next.pendingUserMessages).toEqual([]);
    expect(next.turnFocusAnchorAliases.get("provider-echo-a")).toBe(
      "pending-a",
    );
    expect(next.conversation?.events[0]).toMatchObject({
      id: "provider-echo-a",
      body: "provider canonical body",
    });
  });

  test("incremental retry echoes keep the rapid-send focus alias bounded to B", () => {
    const current = {
      ...streamingState(),
      pendingUserMessages: [
        pending({
          id: "pending-a",
          dispatchRequestId: "request-a-retry",
          dispatchAttemptOrder: 3,
        }),
        pending({
          id: "pending-b",
          dispatchRequestId: "request-b",
          dispatchAttemptOrder: 2,
        }),
      ],
    };
    const providerB = {
      id: "provider-b",
      seq: 11,
      kind: "user_message" as const,
      body: "B from provider",
    };
    const afterB = interfaceChatThreadReducer(current, {
      type: "snapshot",
      generation: 1,
      payload: {
        request_id: "stream-a",
        conversation_id: "thread-a",
        revision: 8,
        conversation: {
          available: true,
          session_id: "thread-a",
          events: [providerB],
        },
      },
    });
    expect(afterB.pendingUserMessages.map((message) => message.id)).toEqual([
      "pending-a",
    ]);
    expect([...afterB.turnFocusAnchorAliases]).toEqual([
      ["provider-b", "pending-b"],
    ]);

    const afterA = interfaceChatThreadReducer(afterB, {
      type: "snapshot",
      generation: 1,
      payload: {
        request_id: "stream-a",
        conversation_id: "thread-a",
        revision: 9,
        conversation: {
          available: true,
          session_id: "thread-a",
          events: [
            providerB,
            {
              id: "provider-a-retry",
              seq: 12,
              kind: "user_message",
              body: "retried A from provider",
            },
          ],
        },
      },
    });
    expect(afterA.pendingUserMessages).toEqual([]);
    expect([...afterA.turnFocusAnchorAliases]).toEqual([
      ["provider-b", "pending-b"],
    ]);
  });

  test("snapshot replacement publishes running and terminal Activity exactly", () => {
    const running = interfaceChatThreadReducer(streamingState(), {
      type: "snapshot",
      generation: 1,
      payload: {
        request_id: "stream-a",
        conversation_id: "thread-a",
        revision: 8,
        conversation: {
          available: true,
          session_id: "thread-a",
          activity: activity(),
          events: [],
        },
      },
    });
    expect(running.conversation?.activity).toEqual(activity());

    const terminal = interfaceChatThreadReducer(running, {
      type: "snapshot",
      generation: 1,
      payload: {
        request_id: "stream-a",
        conversation_id: "thread-a",
        revision: 9,
        conversation: {
          available: true,
          session_id: "thread-a",
          activity: activity("completed"),
          events: [],
        },
      },
    });
    expect(terminal.conversation?.activity).toEqual(activity("completed"));
  });

  test("delta distinguishes absent Activity from terminal update and explicit clear", () => {
    const base = streamingState(activity());
    const absent = interfaceChatThreadReducer(base, {
      type: "delta",
      generation: 1,
      delta: {
        request_id: "stream-a",
        conversation_id: "thread-a",
        base_revision: 7,
        revision: 8,
        upserts: [],
        deletes: [],
      },
    });
    expect(absent.conversation?.activity).toBe(base.conversation?.activity);

    const terminal = interfaceChatThreadReducer(absent, {
      type: "delta",
      generation: 1,
      delta: {
        request_id: "stream-a",
        conversation_id: "thread-a",
        base_revision: 8,
        revision: 9,
        activity: activity("failed"),
        upserts: [],
        deletes: [],
      },
    });
    expect(terminal.conversation?.activity).toEqual(activity("failed"));

    const cleared = interfaceChatThreadReducer(terminal, {
      type: "delta",
      generation: 1,
      delta: {
        request_id: "stream-a",
        conversation_id: "thread-a",
        base_revision: 9,
        revision: 10,
        activity: null,
        upserts: [],
        deletes: [],
      },
    });
    expect(cleared.conversation?.activity).toBeUndefined();
  });

  test("a comic's row moving on is a change even while its words stay, through the wire's shape", () => {
    const row = (state: string) => ({
      id: "comic:mc-1", seq: 1, kind: "status", role: "assistant", title: "Comic", body: "A comic is being drawn.", source: "comic",
      comic_json: JSON.stringify({ id: "mc-1", state }),
    });
    let state = streamingState(activity());
    for (const [index, now] of ["thinking", "ready"].entries()) {
      const delta = deltaPayload({
        request_id: "stream-a", conversation_id: "thread-a", base_revision: 7 + index, revision: 8 + index, upserts: [row(now)], deletes: [],
      } as never);
      state = interfaceChatThreadReducer(state, { type: "delta", generation: 1, delta });
      expect(JSON.parse(state.conversation!.events.find((event) => event.id === "comic:mc-1")!.comic_json!)).toEqual({ id: "mc-1", state: now });
    }
  });

  test("sync status and local optimistic input never create or mutate Activity", () => {
    const current = streamingState(activity());
    const synced = interfaceChatThreadReducer(current, {
      type: "sync_status",
      generation: 1,
      status: {
        request_id: "stream-a",
        conversation_id: "thread-a",
        revision: 8,
        state: "ready",
      },
    });
    expect(synced.conversation?.activity).toBe(current.conversation?.activity);

    const local = interfaceChatThreadReducer(streamingState(), {
      type: "add_pending_user_message",
      message: {
        id: "local-only",
        body: "hello",
        sentText: "hello",
        attachments: [],
        createdAt: "2026-07-17T10:00:03.000Z",
        lifecycle: "pending",
        dispatchRequestId: "request-local",
      },
    });
    expect(local.conversation?.activity).toBeUndefined();
  });

  test("Brain admission user_message clears Pending and survives empty restart snapshot", () => {
    const requestId = "app-request-pending-1";
    const admissionId = requestId;
    const body = "accepted user body for pending clear";
    const withPending = interfaceChatThreadReducer(streamingState(), {
      type: "add_pending_user_message",
      message: pending({
        id: "local-pending",
        body,
        sentText: body,
        dispatchRequestId: requestId,
        createdAfterEventIds: ["history"],
      }),
    });
    expect(withPending.pendingUserMessages).toHaveLength(1);

    const admitted = interfaceChatThreadReducer(withPending, {
      type: "snapshot",
      generation: 1,
      payload: {
        request_id: "stream-a",
        conversation_id: "thread-a",
        revision: 9,
        conversation: {
          available: true,
          session_id: "brain-thread:thread-a",
          events: [
            { id: "history", seq: 1, kind: "user_message", body: "earlier" },
            { id: admissionId, seq: 2, kind: "user_message", body },
            {
              id: "assistant-1",
              seq: 3,
              kind: "assistant_message",
              body: "assistant reply after cwd vanished",
            },
          ],
        },
      },
    });
    expect(admitted.pendingUserMessages).toEqual([]);
    expect(admitted.conversation?.events.map((event) => event.id)).toEqual([
      "history",
      admissionId,
      "assistant-1",
    ]);

    const disconnected = interfaceChatThreadReducer(admitted, {
      type: "stream_error",
      error: "connection_closed",
      generation: 1,
    });
    const restarted = interfaceChatThreadReducer(disconnected, {
      type: "stream_start",
      generation: 2,
    });
    const afterRestart = interfaceChatThreadReducer(restarted, {
      type: "snapshot",
      generation: 2,
      payload: {
        request_id: "stream-b",
        conversation_id: "thread-a",
        revision: 9,
        conversation: {
          available: true,
          session_id: "brain-thread:thread-a",
          events: [
            { id: "history", seq: 1, kind: "user_message", body: "earlier" },
            { id: admissionId, seq: 2, kind: "user_message", body },
            {
              id: "assistant-1",
              seq: 3,
              kind: "assistant_message",
              body: "assistant reply after cwd vanished",
            },
          ],
        },
      },
    });
    expect(afterRestart.pendingUserMessages).toEqual([]);
    expect(afterRestart.conversation?.events.map((event) => event.id)).toEqual([
      "history",
      admissionId,
      "assistant-1",
    ]);

    // Later provider echo of the same admitted body must not reopen Pending.
    const echoed = interfaceChatThreadReducer(afterRestart, {
      type: "snapshot",
      generation: 2,
      payload: {
        request_id: "stream-b",
        conversation_id: "thread-a",
        revision: 10,
        conversation: {
          available: true,
          session_id: "brain-thread:thread-a",
          events: [
            { id: "history", seq: 1, kind: "user_message", body: "earlier" },
            { id: admissionId, seq: 2, kind: "user_message", body },
            {
              id: "assistant-1",
              seq: 3,
              kind: "assistant_message",
              body: "assistant reply after cwd vanished",
            },
          ],
        },
      },
    });
    expect(echoed.pendingUserMessages).toEqual([]);
  });

  test("exact receipt match clears Pending even when admission seq is inside the send boundary", () => {
    // Live duplicate proof: id=msh1e2ak_atzbs1 arrived while FIFO seq bounds
    // still blocked causal consumption of that same event.
    const receiptId = "msh1e2ak_atzbs1";
    const body = "duplicate pending plus durable admission";
    const withPending = interfaceChatThreadReducer(streamingState(), {
      type: "add_pending_user_message",
      message: pending({
        id: "local-optimistic",
        body,
        sentText: body,
        dispatchRequestId: receiptId,
        createdAfterMaxSeq: 99,
        createdAfterEventIds: ["history"],
      }),
    });
    expect(withPending.pendingUserMessages).toHaveLength(1);

    const admitted = interfaceChatThreadReducer(withPending, {
      type: "snapshot",
      generation: 1,
      payload: {
        request_id: "stream-a",
        conversation_id: "thread-a",
        revision: 11,
        conversation: {
          available: true,
          session_id: "brain-thread:thread-a",
          events: [
            { id: "history", seq: 1, kind: "user_message", body: "earlier" },
            { id: receiptId, seq: 5, kind: "user_message", body },
          ],
        },
      },
    });
    expect(admitted.pendingUserMessages).toEqual([]);
    expect(
      admitted.conversation?.events.filter(
        (event) => event.kind === "user_message" && event.body === body,
      ),
    ).toHaveLength(1);
    expect(admitted.turnFocusAnchorAliases.get(receiptId)).toBe(
      "local-optimistic",
    );
  });
});

describe("authoritative delta deletes", () => {
  function snapshotState(
    events: Array<{ id: string; seq: number; kind: "user_message" | "assistant_message" | "tool"; body?: string }>,
  ) {
    return {
      ...state([]),
      conversation: {
        available: true,
        session_id: "thread-a",
        source: "opencode_db",
        events: events.map((event) => ({
          id: event.id,
          seq: event.seq,
          kind: event.kind,
          body: event.body ?? event.id,
        })),
      },
      streamCursor: { requestId: "stream-a", conversationId: "thread-a", revision: 7, generation: 1 },
    };
  }

  test("delta deletes remove exactly the listed events", () => {
    const base = snapshotState([
      { id: "msg:1", seq: 1, kind: "user_message" },
      { id: "msg:2", seq: 2, kind: "assistant_message" },
      { id: "tool:3", seq: 3, kind: "tool" },
    ]);
    const next = interfaceChatThreadReducer(base, {
      type: "delta",
      generation: 1,
      delta: {
        request_id: "stream-a",
        conversation_id: "thread-a",
        revision: 8,
        base_revision: 7,
        upserts: [],
        deletes: ["msg:1", "tool:3"],
      },
    });
    expect(next.conversation?.events.map((event) => event.id)).toEqual([
      "msg:2",
    ]);
  });

  test("a delta without deletes never erases events", () => {
    const base = snapshotState([
      { id: "msg:1", seq: 1, kind: "user_message" },
      { id: "msg:2", seq: 2, kind: "assistant_message" },
    ]);
    const next = interfaceChatThreadReducer(base, {
      type: "delta",
      generation: 1,
      delta: {
        request_id: "stream-a",
        conversation_id: "thread-a",
        revision: 8,
        base_revision: 7,
        upserts: [{ id: "msg:2", seq: 2, kind: "assistant_message", body: "streamed more" }],
        deletes: [],
      },
    });
    expect(next.conversation?.events.map((event) => event.id)).toEqual([
      "msg:1",
      "msg:2",
    ]);
    expect(
      next.conversation?.events.find((event) => event.id === "msg:2")?.body,
    ).toBe("streamed more");
  });

  test("an upsert that cleans to droppable removes the stale base event", () => {
    const base = snapshotState([
      { id: "msg:1", seq: 1, kind: "user_message" },
      { id: "tool:2", seq: 2, kind: "tool" },
    ]);
    // The provider's authoritative update carries no visible fields anymore
    // (including an empty tool_name), so the Interface drop rules remove it;
    // the stale base card must not linger with the superseded content.
    const next = interfaceChatThreadReducer(base, {
      type: "delta",
      generation: 1,
      delta: {
        request_id: "stream-a",
        conversation_id: "thread-a",
        revision: 8,
        base_revision: 7,
        upserts: [
          {
            id: "tool:2",
            seq: 2,
            kind: "tool",
            tool_name: "  ",
            input: " ",
            output: " ",
            status: "done",
          },
        ],
        deletes: [],
      },
    });
    expect(next.conversation?.events.map((event) => event.id)).toEqual([
      "msg:1",
    ]);
  });

  test("revisit reuse never serves content that changed in any field", () => {
    const baseEvents: Array<{
      id: string;
      seq: number;
      kind: "user_message" | "assistant_message" | "tool";
      body?: string;
      unread?: boolean;
    }> = [
      { id: "msg:1", seq: 1, kind: "user_message", body: "first" },
      { id: "msg:2", seq: 2, kind: "assistant_message", body: "second" },
    ];
    const first = interfaceChatThreadReducer(
      { ...state([]), streamCursor: { requestId: "stream-a", conversationId: "thread-a", revision: 0, generation: 1 } },
      {
        type: "snapshot",
        generation: 1,
        payload: {
          request_id: "stream-a",
          conversation_id: "thread-a",
          revision: 1,
          conversation: {
            available: true,
            session_id: "thread-a",
            source: "opencode_db",
            events: baseEvents.map((event) => ({ ...event })),
          },
        },
      },
    );
    expect(first.conversation?.events).toHaveLength(2);

    // Revisit with an identical history reuses the cleaned projection.
    const revisit = interfaceChatThreadReducer(
      { ...state([]), streamCursor: { requestId: "stream-a", conversationId: "thread-a", revision: 0, generation: 2 } },
      {
        type: "snapshot",
        generation: 2,
        payload: {
          request_id: "stream-a",
          conversation_id: "thread-a",
          revision: 1,
          conversation: {
            available: true,
            session_id: "thread-a",
            source: "opencode_db",
            events: baseEvents.map((event) => ({ ...event })),
          },
        },
      },
    );
    expect(revisit.conversation?.events).toHaveLength(2);

    // A field the old 32-bit fingerprint omitted (unread) must force a fresh
    // clean instead of serving the stale cleaned event.
    const changedUnread = interfaceChatThreadReducer(
      { ...state([]), streamCursor: { requestId: "stream-a", conversationId: "thread-a", revision: 0, generation: 3 } },
      {
        type: "snapshot",
        generation: 3,
        payload: {
          request_id: "stream-a",
          conversation_id: "thread-a",
          revision: 1,
          conversation: {
            available: true,
            session_id: "thread-a",
            source: "opencode_db",
            events: [
              { id: "msg:1", seq: 1, kind: "user_message", body: "first" },
              { id: "msg:2", seq: 2, kind: "assistant_message", body: "second", unread: true },
            ],
          },
        },
      },
    );
    expect(
      changedUnread.conversation?.events.find((event) => event.id === "msg:2")
        ?.unread,
    ).toBe(true);
  });
});

describe("fresh-generation unavailable snapshots never erase a populated timeline", () => {
  function populatedState() {
    return {
      ...state([]),
      conversation: {
        available: true,
        session_id: "thread-a",
        source: "pi_session_jsonl",
        events: [
          { id: "provider-1", seq: 1, kind: "user_message" as const, body: "history" },
          { id: "provider-2", seq: 2, kind: "assistant_message" as const, body: "settled" },
        ],
      },
      streamCursor: {
        requestId: "stream-a",
        conversationId: "thread-a",
        revision: 5,
        generation: 1,
      },
    };
  }

  test("cursor loss on reconnect cannot replace history with an unavailable empty load", () => {
    const reconnected = interfaceChatThreadReducer(populatedState(), {
      type: "stream_start",
      generation: 2,
    });
    const accepted = interfaceChatThreadReducer(reconnected, {
      type: "snapshot",
      generation: 2,
      payload: {
        request_id: "stream-b",
        conversation_id: "",
        revision: 1,
        conversation: {
          available: false,
          reason: "transcript_not_found",
          events: [],
        },
      },
    });
    // The populated timeline survives the cursor loss; the stream still
    // advances on the same conversation identity.
    expect(accepted.conversation?.events.map((event) => event.id)).toEqual([
      "provider-1",
      "provider-2",
    ]);
    expect(accepted.loading).toBe(false);
    expect(accepted.awaitingSnapshot).toBe(false);
    expect(accepted.streamCursor).toEqual({
      requestId: "stream-b",
      conversationId: "thread-a",
      revision: 1,
      generation: 2,
    });
  });

  test("the held timeline resumes with the delta on the accepted base", () => {
    const reconnected = interfaceChatThreadReducer(populatedState(), {
      type: "stream_start",
      generation: 2,
    });
    const held = interfaceChatThreadReducer(reconnected, {
      type: "snapshot",
      generation: 2,
      payload: {
        request_id: "stream-b",
        conversation_id: "",
        revision: 1,
        conversation: {
          available: false,
          reason: "transcript_not_found",
          events: [],
        },
      },
    });
    const resumed = interfaceChatThreadReducer(held, {
      type: "delta",
      generation: 2,
      delta: {
        request_id: "stream-b",
        conversation_id: "thread-a",
        base_revision: 1,
        revision: 2,
        upserts: [
          { id: "provider-1", seq: 1, kind: "user_message", body: "history" },
          { id: "provider-2", seq: 2, kind: "assistant_message", body: "settled" },
          { id: "provider-3", seq: 3, kind: "assistant_message", body: "new activity" },
        ],
        deletes: [],
      },
    });
    expect(resumed.conversation?.events.map((event) => event.id)).toEqual([
      "provider-1",
      "provider-2",
      "provider-3",
    ]);
  });

  test("a genuinely different conversation still replaces wholesale", () => {
    const reconnected = interfaceChatThreadReducer(populatedState(), {
      type: "stream_start",
      generation: 2,
    });
    const replaced = interfaceChatThreadReducer(reconnected, {
      type: "snapshot",
      generation: 2,
      payload: {
        request_id: "stream-b",
        conversation_id: "thread-b",
        revision: 1,
        conversation: {
          available: false,
          reason: "transcript_not_found",
          events: [],
        },
      },
    });
    expect(replaced.conversation?.events).toEqual([]);
    expect(replaced.conversation?.available).toBe(false);
  });

  test("an explicitly available empty snapshot is authoritative and clears", () => {
    const reconnected = interfaceChatThreadReducer(populatedState(), {
      type: "stream_start",
      generation: 2,
    });
    const cleared = interfaceChatThreadReducer(reconnected, {
      type: "snapshot",
      generation: 2,
      payload: {
        request_id: "stream-b",
        conversation_id: "thread-a",
        revision: 1,
        conversation: {
          available: true,
          session_id: "thread-a",
          events: [],
        },
      },
    });
    expect(cleared.conversation?.events).toEqual([]);
    expect(cleared.conversation?.available).toBe(true);
  });
});

describe("one user bubble per send across stream ordering", () => {
  function visibleUserIds(current: ReturnType<typeof state>) {
    const projected = projectTimeline(current.conversation?.events ?? [], null);
    return mergePendingUserMessagesIntoTimeline(
      projected.items,
      current.pendingUserMessages,
    )
      .filter((item) => item.type === "message" && item.role === "user")
      .map((item) => item.id);
  }

  function add(current: ReturnType<typeof state>, id: string, requestId: string) {
    return interfaceChatThreadReducer(current, {
      type: "add_pending_user_message",
      message: {
        ...pending({ id, dispatchRequestId: requestId, body: "same text", sentText: "same text" }),
      },
    });
  }

  function snapshot(
    current: ReturnType<typeof state>,
    events: NonNullable<ReturnType<typeof state>["conversation"]>["events"],
    generation = 1,
    revision = current.streamCursor.revision + 1,
  ) {
    return interfaceChatThreadReducer(current, {
      type: "snapshot",
      generation,
      payload: {
        request_id: `stream-${generation}`,
        conversation_id: "thread-a",
        revision,
        conversation: { available: true, session_id: "thread-a", events },
      },
    });
  }

  const userEvent = (id: string, seq: number) => ({
    id, seq, kind: "user_message" as const, body: "same text",
  });

  test("receipt snapshot before optimistic insertion consumes the local row immediately", () => {
    const canonical = snapshot(state([]), [userEvent("receipt-a", 1)]);
    const next = add(canonical, "local-a", "receipt-a");
    expect(next.pendingUserMessages).toEqual([]);
    expect(next.conversation?.events.map((event) => event.id)).toEqual(["receipt-a"]);
    expect([...next.turnFocusAnchorAliases]).toEqual([["receipt-a", "local-a"]]);
    expect(visibleUserIds(next)).toEqual(["receipt-a"]);
  });

  test("different provider ids consume sends once through delta, snapshot and reconnect", () => {
    let current = snapshot(state([]), [userEvent("history", 1)]);
    current = add(current, "local-a", "receipt-a");
    current = add(current, "local-b", "receipt-b");
    const firstEcho = userEvent("provider-a", 2);
    const delta = {
      type: "delta" as const, generation: 1,
      delta: {
        request_id: "stream-1", conversation_id: "thread-a",
        base_revision: current.streamCursor.revision,
        revision: current.streamCursor.revision + 1,
        upserts: [firstEcho, firstEcho], deletes: [],
      },
    };
    current = interfaceChatThreadReducer(current, delta);
    expect(current.pendingUserMessages.map((row) => row.id)).toEqual(["local-b"]);
    // Snapshot replay of A cannot consume the separate same-body send B.
    current = snapshot(current, [userEvent("history", 1), firstEcho, firstEcho]);
    expect(current.pendingUserMessages.map((row) => row.id)).toEqual(["local-b"]);
    expect(current.conversation?.events.map((event) => event.id)).toEqual(["history", "provider-a"]);
    expect(visibleUserIds(current)).toEqual(["history", "provider-a", "local-b"]);
    current = interfaceChatThreadReducer(current, { type: "stream_start", generation: 2 });
    // Old in-flight delta and a pre-snapshot new-generation delta cannot mutate history.
    current = interfaceChatThreadReducer(current, delta);
    current = interfaceChatThreadReducer(current, { ...delta, generation: 2 });
    current = snapshot(current, [userEvent("history", 1), firstEcho, userEvent("provider-b", 3)], 2, 1);
    expect(current.pendingUserMessages).toEqual([]);
    expect(current.conversation?.events.map((event) => event.id)).toEqual(["history", "provider-a", "provider-b"]);
    current = snapshot(current, current.conversation!.events, 2, 2);
    expect(current.conversation?.events).toHaveLength(3);
    expect(current.pendingUserMessages).toEqual([]);
    expect(visibleUserIds(current)).toEqual(["history", "provider-a", "provider-b"]);
  });

  test("Brain chat shows one bubble per send for receipt rows and uncertain-delivery echoes across reconnect", () => {
    const brainSnapshot = (
      current: ReturnType<typeof state>,
      events: NonNullable<ReturnType<typeof state>["conversation"]>["events"],
      generation = 1,
      revision = current.streamCursor.revision + 1,
    ) =>
      interfaceChatThreadReducer(current, {
        type: "snapshot",
        generation,
        payload: {
          request_id: `stream-${generation}`,
          conversation_id: "brain-thread:thread-a",
          revision,
          conversation: {
            available: true,
            source: "brain_chat",
            session_id: "brain-thread:thread-a",
            events,
          },
        },
      });
    let current = brainSnapshot(state([]), [userEvent("history", 1)]);
    current = add(current, "local-a", "receipt-a");
    current = add(current, "local-b", "receipt-b");
    // A was accepted: the daemon delivers it under its receipt, twice in a
    // replayed snapshot. B came back input_uncertain, so the daemon never
    // projects its receipt; the provider's own record of B is the only
    // daemon row for it and must still consume the local row.
    const receiptA = userEvent("receipt-a", 2);
    const providerB = userEvent("provider-b", 3);
    current = brainSnapshot(current, [userEvent("history", 1), receiptA, receiptA, providerB]);
    expect(current.pendingUserMessages).toEqual([]);
    expect(visibleUserIds(current)).toEqual(["history", "receipt-a", "provider-b"]);

    current = interfaceChatThreadReducer(current, { type: "stream_start", generation: 2 });
    current = brainSnapshot(current, [userEvent("history", 1), receiptA, providerB], 2, 1);
    current = brainSnapshot(current, current.conversation!.events, 2, 2);
    expect(current.pendingUserMessages).toEqual([]);
    expect(visibleUserIds(current)).toEqual(["history", "receipt-a", "provider-b"]);
  });

  test("failed retry is replaced by its receipt once and ignores late failure", () => {
    let current = add(snapshot(state([]), []), "local-a", "receipt-a");
    current = interfaceChatThreadReducer(current, {
      type: "settle_pending_user_message", id: "local-a",
      settlement: { kind: "reject", requestId: "receipt-a", code: "send_input_failed", message: "not submitted" },
    });
    expect(current.pendingUserMessages[0]?.lifecycle).toBe("failed");
    current = interfaceChatThreadReducer(current, {
      type: "begin_pending_user_message_attempt", id: "local-a", requestId: "receipt-a",
    });
    expect(current.pendingUserMessages).toHaveLength(1);
    const echo = userEvent("receipt-a", 1);
    current = snapshot(current, [echo, echo]);
    current = interfaceChatThreadReducer(current, {
      type: "settle_pending_user_message", id: "local-a",
      settlement: { kind: "reject", requestId: "receipt-a", code: "send_input_failed", message: "late failure" },
    });
    expect(current.pendingUserMessages).toEqual([]);
    expect(current.conversation?.events).toHaveLength(1);
    expect(visibleUserIds(current)).toEqual(["receipt-a"]);
  });
});

describe("Brain echo claim across mixed seq spaces", () => {
  // Real shape (scrubbed): the durable Brain timeline numbers rows by position
  // (~5k), while live provider events are numbered line*100+index (~4M).
  const body = "dup-shape single line";
  const providerEchoId = "provider-session:echo-uuid:user";
  const receiptId = "mvekitfg_htkg8k";
  const durable = [
    { id: "h1", seq: 5054, kind: "user_message" as const, body: "earlier" },
    { id: "h2", seq: 5055, kind: "assistant_message" as const, body: "reply" },
  ];
  const liveTool = {
    id: "provider-session:tool-1",
    seq: 4_082_600,
    kind: "status" as const,
    body: "live tool event",
  };
  const brainSnapshot = (
    current: ReturnType<typeof state>,
    events: NonNullable<ReturnType<typeof state>["conversation"]>["events"],
    revision: number,
  ) =>
    interfaceChatThreadReducer(current, {
      type: "snapshot",
      generation: 1,
      payload: {
        request_id: "stream-a",
        conversation_id: "brain-thread:thread-a",
        revision,
        conversation: {
          available: true,
          source: "brain_chat",
          session_id: "brain-thread:thread-a",
          events,
        },
      },
    });
  const visibleUsers = (current: ReturnType<typeof state>) =>
    mergePendingUserMessagesIntoTimeline(
      projectTimeline(current.conversation?.events ?? [], null).items,
      current.pendingUserMessages,
    ).filter((item) => item.type === "message" && item.role === "user");

  test("a provider echo consumes the send when live events outnumber durable seq", () => {
    let current = brainSnapshot(state([]), [...durable, liveTool], 1);
    current = interfaceChatThreadReducer(current, {
      type: "add_pending_user_message",
      message: {
        ...pending({ id: "local-a", body, sentText: body, dispatchRequestId: receiptId }),
      },
    });
    expect(current.pendingUserMessages).toHaveLength(1);

    // The echo reaches the client before the admission row does.
    current = brainSnapshot(
      current,
      [
        ...durable,
        { id: providerEchoId, seq: 5056, kind: "user_message", body },
        liveTool,
      ],
      2,
    );
    expect(current.pendingUserMessages).toEqual([]);
    expect(visibleUsers(current).map((item) => item.id)).toEqual([
      "h1",
      providerEchoId,
    ]);

    // Then the daemon credits the echo to the admission row.
    current = brainSnapshot(
      current,
      [...durable, { id: receiptId, seq: 5056, kind: "user_message", body }, liveTool],
      3,
    );
    expect(current.pendingUserMessages).toEqual([]);
    expect(visibleUsers(current).map((item) => item.id)).toEqual(["h1", receiptId]);
  });
});

describe("Brain Chat live text", () => {
  // A reply streams as a partial row, grows by short-form deltas and is taken over by its final row: the client
  // ends holding exactly the final body, and the timeline keeps one row id throughout (no remount at the swap).
  test("partial row grows and swaps to its final in place", () => {
    let current = streamingState(activity("running"));
    let revision = 7;
    const step = (upserts: Record<string, unknown>[], deletes: string[] = []) => {
      // Through the frame parser the socket uses (a short-form upsert has no body until it is resolved).
      current = interfaceChatThreadReducer(current, {
        type: "delta",
        generation: 1,
        delta: deltaPayload({ type: "codex_conversation_delta", request_id: "stream-a", conversation_id: "thread-a", base_revision: revision, revision: revision + 1, upserts, deletes }),
      });
      revision += 1;
      expect(current.awaitingSnapshot).toBe(false);
      return projectTimeline(current.conversation?.events ?? [], null).items.filter((item) => item.type === "message");
    };
    const live = { id: "live:msg_1:1", seq: 0, timestamp: "2026-12-03T12:00:01.000Z", kind: "assistant_message", role: "assistant", partial: true, stream_key: "msg_1:1" };
    const first = step([{ ...live, body: "The bicycle began in 1817." }]);
    expect(first.map((item) => [item.id, item.body, item.streaming])).toEqual([["reply:msg_1:1", "The bicycle began in 1817.", true]]);
    // A row that only grew comes as its id, kind and new text (the daemon's growthOnly): the rest is the held row.
    const grown = step([{ id: "live:msg_1:1", kind: "assistant_message", partial: true, body_from: "live:msg_1:1", body_append: " It had no pedals." }]);
    expect(grown.map((item) => [item.id, item.body, item.streaming, item.timestamp])).toEqual([["reply:msg_1:1", "The bicycle began in 1817. It had no pedals.", true, "2026-12-03T12:00:01.000Z"]]);
    const final = step(
      [{ id: "s:rec:assistant", seq: 400, timestamp: "2026-12-03T12:00:03.000Z", kind: "assistant_message", role: "assistant", stream_key: "msg_1:1", body_from: "live:msg_1:1", body_append: "\n\nDrais called it a **running machine**." }],
      ["live:msg_1:1"],
    );
    expect(final.map((item) => [item.id, item.body, Boolean(item.streaming)])).toEqual([
      ["reply:msg_1:1", "The bicycle began in 1817. It had no pedals.\n\nDrais called it a **running machine**.", false],
    ]);
    expect(current.conversation?.events.map((event) => [event.id, event.body_from, event.body_append])).toEqual([["s:rec:assistant", undefined, undefined]]);
  });

  test("a short-form body on an event the chat does not hold asks for the snapshot", () => {
    const next = interfaceChatThreadReducer(streamingState(), {
      type: "delta",
      generation: 1,
      delta: {
        request_id: "stream-a", conversation_id: "thread-a", base_revision: 7, revision: 8,
        upserts: [{ id: "live:m:1", seq: 0, kind: "assistant_message", body_from: "live:gone:1", body_append: "x", partial: true }],
        deletes: [],
      },
    });
    expect(next.awaitingSnapshot).toBe(true);
  });
});
