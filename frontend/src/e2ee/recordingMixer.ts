import type { MediaView } from "../media";

// Use only the tracks already available to this participant. Do not request
// extra device permissions, unmute tracks or stop tracks owned by the call.
/**
 * Объединяет аудио и видео участников в поток для записи.
 *
 * @param view — Источник медиапотоков участников.
 */
export function recordingMixer(view: () => MediaView) {
  const mime = ["video/webm;codecs=vp8,opus", "video/webm", "video/mp4"].find(
    (type) => globalThis.MediaRecorder?.isTypeSupported(type),
  );
  if (
    !mime ||
    !globalThis.AudioContext ||
    !HTMLCanvasElement.prototype.captureStream
  )
    throw new Error("Запись недоступна в этом браузере.");
  const canvas = document.createElement("canvas");
  const width = (canvas.width = 1280),
    height = (canvas.height = 720);
  const ctx = canvas.getContext("2d", { alpha: false });
  if (!ctx) throw new Error("Запись недоступна.");
  const stream = canvas.captureStream(15);
  const audio = new AudioContext();
  const destination = audio.createMediaStreamDestination();
  const mix = audio.createDynamicsCompressor();
  mix.connect(destination);
  stream.addTrack(destination.stream.getAudioTracks()[0]);
  const videos = new Map<MediaStreamTrack, HTMLVideoElement>();
  const sources = new Map<MediaStreamTrack, MediaStreamAudioSourceNode>();
  /** Синхронизирует входы микшера с составом встречи. */
  function sync() {
    const state = view();
    const tracks = new Set<MediaStreamTrack>();
    /**
     * Добавляет выбранные дорожки участника в микшер.
     *
     * @param s — Входной поток участника.
     * @param video — Признак видеопотока.
     * @param sound — Добавлять ли звуковую дорожку.
     */
    const include = (s: MediaStream | null, video = true, sound = true) => {
      for (const track of s?.getTracks() ?? [])
        if (
          track.readyState === "live" &&
          track.enabled &&
          (track.kind === "video" ? video : sound)
        )
          tracks.add(track);
    };
    if (state.e2ee && state.encryptionReady && state.active) {
      if (state.screenSharing) include(state.localScreen);
      include(state.localStream, state.cameraEnabled, state.microphoneEnabled);
      for (const peer of state.remoteStreams) include(peer.stream);
    }
    for (const [track, source] of sources)
      if (!tracks.has(track)) {
        source.disconnect();
        sources.delete(track);
      }
    for (const [track, player] of videos)
      if (!tracks.has(track)) {
        player.srcObject = null;
        videos.delete(track);
      }
    for (const track of tracks) {
      if (track.kind === "audio" && !sources.has(track)) {
        const source = audio.createMediaStreamSource(new MediaStream([track]));
        source.connect(mix);
        sources.set(track, source);
      }
      if (track.kind === "video" && !videos.has(track)) {
        const player = document.createElement("video");
        player.muted = true;
        player.playsInline = true;
        player.srcObject = new MediaStream([track]);
        void player.play().catch(() => {});
        videos.set(track, player);
      }
    }
  }
  /** Отрисовывает текущий кадр общей записи. */
  function draw() {
    sync();
    ctx!.fillStyle = "#201525";
    ctx!.fillRect(0, 0, width, height);
    const active = Array.from(videos).filter(
      ([track, video]) =>
        !track.muted && video.readyState >= 2 && video.videoWidth > 0,
    );
    if (!active.length) {
      ctx!.fillStyle = "#f1edf3";
      ctx!.font = "500 32px sans-serif";
      ctx!.textAlign = "center";
      ctx!.fillText("MeetSpace · Аудиоконференция", width / 2, height / 2);
      return;
    }
    const columns = Math.ceil(Math.sqrt(active.length)),
      w = width / columns,
      h = height / Math.ceil(active.length / columns);
    active.forEach(([, video], i) => {
      const scale = Math.min(w / video.videoWidth, h / video.videoHeight);
      const vw = video.videoWidth * scale,
        vh = video.videoHeight * scale;
      ctx!.drawImage(
        video,
        (i % columns) * w + (w - vw) / 2,
        Math.floor(i / columns) * h + (h - vh) / 2,
        vw,
        vh,
      );
    });
  }
  let timer: number;
  /** Освобождает дорожки и звуковые ресурсы микшера. */
  function close() {
    clearInterval(timer);
    for (const video of videos.values()) video.srcObject = null;
    for (const source of sources.values()) source.disconnect();
    for (const track of stream.getTracks()) track.stop();
    if (audio.state !== "closed") void audio.close();
  }
  try {
    const recorder = new MediaRecorder(stream, {
      mimeType: mime,
      videoBitsPerSecond: 1800000,
      audioBitsPerSecond: 96000,
    });
    return {
      mime,
      recorder,
      close,
      /** Возобновляет обработку звука. */
      async resume() {
        await audio.resume();
      },
      /**
       * Начинает захват смешанного потока.
       *
       * @param onError — Обработчик ошибки записи.
       */
      start(onError: () => void) {
        draw();
        timer = window.setInterval(() => {
          try {
            draw();
          } catch {
            onError();
          }
        }, 1000 / 15);
        recorder.start(3000);
      },
    };
  } catch (e) {
    close();
    throw e;
  }
}
