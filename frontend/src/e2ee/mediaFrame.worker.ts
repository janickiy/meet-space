import { FrameSession } from "./mediaFrame";

type Frame = { data: ArrayBuffer; type?: string };
type Transformer = {
  readable: ReadableStream<Frame>;
  writable: WritableStream<Frame>;
  options: { source?: number; video: boolean };
  generateKeyFrame?(): Promise<unknown>;
  sendKeyFrameRequest?(): Promise<unknown>;
};
type Command =
  | { kind: "suspend" }
  | { kind: "refresh"; expires: number }
  | {
      kind: "install";
      expires: number;
      base: Uint8Array<ArrayBuffer>;
      self: number;
      members: number;
    };

const scope = self as unknown as {
  onrtctransform: (event: { transformer: Transformer }) => void;
  onmessage: (event: MessageEvent<Command>) => void;
  postMessage: (event: string) => void;
};
let current: FrameSession | undefined;
let expires = 0;
const videos = new Set<Transformer>();

function fail() {
  current?.destroy();
  current = undefined;
  scope.postMessage("failed");
}

async function requestKeyFrame(transformer: Transformer) {
  try {
    if (transformer.options.source === undefined)
      await transformer.sendKeyFrameRequest?.();
    else await transformer.generateKeyFrame?.();
  } catch {
    // Inactive tracks cannot request key frames until the next negotiation.
  }
}

scope.onmessage = ({ data }) => {
  if (data.kind === "refresh") {
    expires = data.expires;
    return;
  }
  current?.destroy();
  current = undefined;
  if (data.kind === "install") {
    current = new FrameSession(data.base, data.members, data.self);
    expires = data.expires;
    for (const transformer of videos) void requestKeyFrame(transformer);
  }
};

scope.onrtctransform = ({ transformer }) => {
  const { source, video } = transformer.options;
  if (video) videos.add(transformer);
  const transform = new TransformStream<Frame, Frame>({
    async transform(frame, controller) {
      const session = current;
      if (!session || Date.now() >= expires || !frame.data.byteLength) return;
      const prefix = video ? (frame.type === "key" ? 10 : 3) : 1;
      const bytes = new Uint8Array(frame.data);
      try {
        const output =
          source === undefined
            ? await session.receive(video, bytes, prefix)
            : await session.send(source, bytes, prefix);
        if (session !== current || Date.now() >= expires) return;
        frame.data = output.buffer;
        controller.enqueue(frame);
      } catch {
        // Incoming corruption, replay and frames from another epoch are
        // normal on a lossy connection. Encryption errors are fatal.
        if (source !== undefined && session === current) fail();
      }
    },
  });
  void transformer.readable
    .pipeThrough(transform)
    .pipeTo(transformer.writable)
    .catch(fail)
    .finally(() => videos.delete(transformer));
};
