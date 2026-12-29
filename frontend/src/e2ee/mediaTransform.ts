type Source = "microphone" | "camera" | "audio/screen" | "video/screen";
const slots = {
  microphone: 0,
  camera: 1,
  "audio/screen": 2,
  "video/screen": 3,
};

export class MediaTransform {
  private worker: Worker;
  constructor(fail: () => void) {
    if (
      !isSecureContext ||
      typeof RTCRtpScriptTransform !== "function" ||
      !("transform" in RTCRtpSender.prototype) ||
      !("transform" in RTCRtpReceiver.prototype)
    )
      throw new Error(
        "Сквозное шифрование звонков недоступно. Откройте MeetSpace в актуальной версии браузера по HTTPS.",
      );
    const worker = new Worker(
      new URL("./mediaFrame.worker.ts", import.meta.url),
      { type: "module" },
    );
    worker.onerror = worker.onmessageerror = worker.onmessage = fail;
    this.worker = worker;
  }

  send(sender: RTCRtpSender, source: Source) {
    sender.transform = new RTCRtpScriptTransform(this.worker, {
      source: slots[source],
      video: Boolean(slots[source] % 2),
    });
  }

  receive(receiver: RTCRtpReceiver) {
    receiver.transform = new RTCRtpScriptTransform(this.worker, {
      video: receiver.track.kind === "video",
    });
  }

  install(
    base: Uint8Array<ArrayBuffer>,
    members: number,
    self: number,
    expires: number,
  ) {
    this.worker.postMessage({ kind: "install", base, members, self, expires }, [
      base.buffer,
    ]);
  }

  refresh(expires: number) {
    this.worker.postMessage({ kind: "refresh", expires });
  }

  suspend() {
    this.worker.postMessage({ kind: "suspend" });
  }

  stop() {
    this.worker.terminate();
  }
}
