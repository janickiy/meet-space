type Source = "microphone" | "camera" | "audio/screen" | "video/screen";
const slots = {
  microphone: 0,
  camera: 1,
  "audio/screen": 2,
  "video/screen": 3,
};

export class MediaTransform {
  private worker: Worker;
  /**
   * Создаёт обработчик защиты медиапотоков.
   *
   * @param fail — Обработчик ошибки преобразования потока.
   */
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

  /**
   * Подключает защиту исходящего потока.
   *
   * @param sender — Отправитель дорожки WebRTC.
   * @param source — Источник медиапотока.
   */
  send(sender: RTCRtpSender, source: Source) {
    sender.transform = new RTCRtpScriptTransform(this.worker, {
      source: slots[source],
      video: Boolean(slots[source] % 2),
    });
  }

  /**
   * Подключает проверку входящего потока.
   *
   * @param receiver — Получатель дорожки WebRTC.
   */
  receive(receiver: RTCRtpReceiver) {
    receiver.transform = new RTCRtpScriptTransform(this.worker, {
      video: receiver.track.kind === "video",
    });
  }

  /**
   * Устанавливает ключевой материал и срок действия текущего состава.
   *
   * @param base — Исходный ключ медиасеанса.
   * @param members — Число участников в текущем составе.
   * @param self — Индекс локального устройства.
   * @param expires — Время окончания действия.
   */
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

  /**
   * Продлевает срок действия подтверждённого состава.
   *
   * @param expires — Время окончания действия.
   */
  refresh(expires: number) {
    this.worker.postMessage({ kind: "refresh", expires });
  }

  /** Приостанавливает обработку до получения новых ключей. */
  suspend() {
    this.worker.postMessage({ kind: "suspend" });
  }

  /** Завершает работу обработчика медиапотоков. */
  stop() {
    this.worker.terminate();
  }
}
