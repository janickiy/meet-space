import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import { AuthProvider } from "../../../src/auth";
import {
  MediaTile,
  RealtimePanel,
} from "../../../src/components/RealtimePanel";
import type { Participant, RealtimeEvent } from "../../../src/types";
import { markLogout } from "../../../src/utils";

const root = createRoot(document.getElementById("root")!);
const name = "Участник";
const sinkAttempts: string[] = [];
let stream = new MediaStream();
let sinkId = "pending";
let video = true;
let autoplayAllowed = false;
let resolveSink: (() => void) | undefined;
let rejectSink: (() => void) | undefined;

HTMLMediaElement.prototype.play = () =>
  autoplayAllowed
    ? Promise.resolve()
    : Promise.reject(
        new DOMException("Test autoplay policy", "NotAllowedError"),
      );

HTMLMediaElement.prototype.setSinkId = async function (id) {
  sinkAttempts.push(id);
  if (id === "pending") {
    await new Promise<void>((resolve, reject) => {
      resolveSink = resolve;
      rejectSink = () =>
        reject(new DOMException("Test output", "NotFoundError"));
    });
  }
  this.dataset.sink = id;
};

function render() {
  flushSync(() =>
    root.render(
      <MediaTile name={name} stream={stream} sinkId={sinkId} video={video} />,
    ),
  );
}

function conferenceFixture() {
  const queryClient = new QueryClient();
  markLogout();
  const listeners = { added: 0, removed: 0 };
  const addListener = window.addEventListener;
  const removeListener = window.removeEventListener;
  window.addEventListener = (name, ...args) => {
    if (name === "keydown") listeners.added++;
    addListener.call(window, name, ...args);
  };
  window.removeEventListener = (name, ...args) => {
    if (name === "keydown") listeners.removed++;
    removeListener.call(window, name, ...args);
  };
  let membership: Participant = {
    id: "local-participant",
    conferenceId: "test-conference",
    userId: null,
    displayName: "Участник",
    role: "guest",
    status: "joined",
    admissionState: "admitted",
    createdAt: new Date().toISOString(),
    updatedAt: new Date().toISOString(),
    joinedAt: null,
    leftAt: null,
  };
  const sent: { type: string; id: string }[] = [];
  const onEvent = { current: (_event: RealtimeEvent) => {} };
  const live = {
    state: {
      connectionId: "test-connection",
      participantId: membership.id,
      participants: [],
      status: "active" as const,
    },
    status: "Подключено",
    error: null,
    send(type: string) {
      const id = crypto.randomUUID();
      sent.push({ type, id });
      return id;
    },
    onEvent,
    subscribe() {
      return () => {};
    },
    reconnect() {},
  };
  let captures = 0;
  navigator.mediaDevices.getUserMedia = async () => {
    captures++;
    throw new DOMException("Test camera denied", "NotAllowedError");
  };
  function renderConference(status: string) {
    flushSync(() =>
      root.render(
        <QueryClientProvider client={queryClient}>
          <AuthProvider>
            <RealtimePanel
              conferenceId={membership.conferenceId}
              membership={membership}
              live={{ ...live, status }}
            />
          </AuthProvider>
        </QueryClientProvider>,
      ),
    );
  }
  renderConference(live.status);
  return {
    listeners,
    joined: () => sent.some(({ type }) => type === "media.join"),
    join() {
      onEvent.current({
        version: 1,
        id: crypto.randomUUID(),
        type: "media.joined",
        replyTo: sent.find(({ type }) => type === "media.join")!.id,
        conferenceId: membership.conferenceId,
        timestamp: new Date().toISOString(),
        data: {
          mediaPeerId: crypto.randomUUID(),
          workerId: "test-worker",
          maxPeers: 2,
          tracks: [],
          iceServers: [],
        },
      });
    },
    update() {
      const before = { ...listeners };
      for (let change = 1; change <= 20; change++)
        renderConference(`Статус ${change}`);
      return {
        added: listeners.added - before.added,
        removed: listeners.removed - before.removed,
        joins: sent.filter(({ type }) => type === "media.join").length,
      };
    },
    getCaptures: () => captures,
    setCameraBlocked(blocked: boolean) {
      membership = { ...membership, cameraBlocked: blocked };
      renderConference(live.status);
    },
    unmount() {
      root.unmount();
      return { added: listeners.added, removed: listeners.removed };
    },
  };
}

Object.assign(window, {
  mediaFixture: {
    sinkAttempts,
    changeSink() {
      sinkId = "selected";
      render();
    },
    rejectSink() {
      rejectSink?.();
    },
    resolveSink() {
      resolveSink?.();
    },
    changeStream() {
      autoplayAllowed = true;
      stream = new MediaStream();
      video = false;
      render();
    },
    conferenceFixture,
  },
});
render();
