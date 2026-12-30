import { useEffect, useEffectEvent, useRef, useState } from "react";
import { QRCodeSVG } from "qrcode.react";
import { Button, ErrorNotice } from "../components/ui";
import {
  approveOffer,
  makeOffer,
  receiveOffer,
  scanOffer,
} from "./pairingProtocol";
import {
  approveLogin,
  fetchRequest,
  temporaryPollFailure,
  invitationURL,
  type LoginRequest,
} from "./qrLogin";
import { base64, bytes, string, utf8 } from "./vault";
import "./pairing.css";

// Let the trusted phone's camera open the signed offer without sending it
// to the web server. The URL fragment is cleared before verification.
const offerURL = location.origin + "/app/settings#ms-pair=";

type Request = Awaited<ReturnType<typeof makeOffer>>;
type Approval = Awaited<ReturnType<typeof scanOffer>> | LoginRequest;

/**
 * Показывает запрос подключения браузера и ждёт подтверждения.
 *
 * @param userId — Идентификатор пользователя.
 * @param rootKey — Открытый корневой ключ аккаунта.
 * @param label — Отображаемое название устройства.
 * @param onConnected — Обработчик успешного подключения устройства.
 */
export function ShowPairing({
  userId,
  rootKey,
  label,
  onConnected,
}: {
  userId: string;
  rootKey: string;
  label: string;
  onConnected: () => Promise<void>;
}) {
  const [active, setActive] = useState(false);
  const [offer, setOffer] =
    useState<
      Pick<
        Request,
        "qr" | "fingerprint" | "expires" | "label" | "rootKey" | "userId"
      >
    >();
  const [error, setError] = useState("");
  const connected = useEffectEvent(onConnected);

  useEffect(() => {
    if (!active) return;
    const controller = new AbortController();
    const { signal } = controller;
    let timer: number;
    let expiry: number;
    /**
     * Останавливает ожидание ответа на запрос подключения.
     *
     * @param message — Текст уведомления после остановки.
     */
    function stop(message: string) {
      if (signal.aborted) return;
      controller.abort();
      setOffer(undefined);
      setError(message);
      setActive(false);
    }
    /**
     * Проверяет, подписало ли доверенное устройство запрос.
     *
     * @param request — Запрос привязки устройства.
     */
    async function poll(request: Request) {
      try {
        const ready = await receiveOffer(request, signal);
        if (signal.aborted) return;
        if (!ready) {
          timer = window.setTimeout(() => void poll(request), 3000);
          return;
        }
      } catch {
        return stop(
          "Не удалось проверить подтверждение. Покажите новый QR-код.",
        );
      }
      stop("");
      try {
        await connected();
      } catch {
        setError(
          "Устройство подключено. Обновите страницу, чтобы увидеть изменения.",
        );
      }
    }
    void makeOffer(userId, rootKey, label)
      .then((request) => {
        if (signal.aborted) return;
        const { qr, fingerprint, expires, label, rootKey, userId } = request;
        setOffer({ qr, fingerprint, expires, label, rootKey, userId });
        expiry = window.setTimeout(
          () => stop("Срок действия QR-кода истёк. Покажите новый код."),
          request.expires - Date.now(),
        );
        timer = window.setTimeout(() => void poll(request), 3000);
      })
      .catch(() =>
        stop(
          "Не удалось создать QR-код. Проверьте название устройства и обновите браузер.",
        ),
      );
    return () => {
      controller.abort();
      window.clearTimeout(timer);
      window.clearTimeout(expiry);
    };
  }, [active, userId, rootKey, label]);

  return (
    <div className="pairing">
      {active ? (
        <>
          <p>
            Наведите камеру доверенного устройства на код. Откройте ссылку в
            браузере, где вы вошли в MeetSpace, и сверьте коды на обоих экранах.
          </p>
          {offer &&
            offer.label === label.trim() &&
            offer.rootKey === rootKey &&
            offer.userId === userId && (
              <>
                <QRCodeSVG
                  value={offerURL + base64(utf8(offer.qr))}
                  size={340}
                  level="M"
                  marginSize={4}
                  className="pairing-qr"
                  title="QR-код подключения устройства"
                />
                <strong className="pairing-fingerprint">
                  {offer.fingerprint}
                </strong>
                <p>
                  QR-код действует до{" "}
                  {new Date(offer.expires).toLocaleTimeString("ru-RU")}.
                </p>
              </>
            )}
          <Button
            type="button"
            variant="outline"
            onClick={() => {
              setActive(false);
              setOffer(undefined);
            }}
          >
            Отменить
          </Button>
        </>
      ) : (
        <Button
          type="button"
          disabled={!label.trim()}
          onClick={() => {
            setError("");
            setActive(true);
          }}
        >
          Показать QR-код
        </Button>
      )}
      <ErrorNotice>{error}</ErrorNotice>
    </div>
  );
}

// Decode locally. No image, camera frame or QR payload is uploaded.
/**
 * Распознаёт содержимое QR-кода на изображении.
 *
 * @param source — Изображение с QR-кодом.
 */
async function readQR(source: HTMLVideoElement | ImageBitmap) {
  const { default: jsQR } = await import("jsqr");
  const camera = source instanceof HTMLVideoElement;
  const width = camera ? source.videoWidth : source.width;
  const height = camera ? source.videoHeight : source.height;
  if (!width || !height) return;
  const scale = Math.min(1, (camera ? 1024 : 2400) / Math.max(width, height));
  const canvas = document.createElement("canvas");
  canvas.width = Math.round(width * scale);
  canvas.height = Math.round(height * scale);
  const context = canvas.getContext("2d");
  if (!context) throw new Error();
  context.drawImage(source, 0, 0, canvas.width, canvas.height);
  const { data } = context.getImageData(0, 0, canvas.width, canvas.height);
  return jsQR(data, canvas.width, canvas.height, {
    inversionAttempts: "dontInvert",
  })?.data;
}

/**
 * Читает QR-код из выбранного файла.
 *
 * @param file — Снимок QR-кода.
 */
export async function readFile(file: File) {
  if (
    file.size > 12 * 1024 * 1024 ||
    !["image/png", "image/jpeg", "image/webp"].includes(file.type)
  )
    throw new Error();
  const bitmap = await createImageBitmap(file);
  try {
    return await readQR(bitmap);
  } finally {
    bitmap.close();
  }
}

/**
 * Распознаёт QR-код в кадрах камеры до получения результата или отмены.
 *
 * @param player — Видеоэлемент для чтения кадров камеры.
 * @param signal — Сигнал отмены операции.
 */
export async function readCamera(
  player: HTMLVideoElement | null,
  signal: AbortSignal,
) {
  if (!player) throw new Error();
  const stream = await navigator.mediaDevices.getUserMedia({
    video: { facingMode: { ideal: "environment" }, width: { ideal: 1280 } },
    audio: false,
  });
  /** Освобождает захваченные дорожки камеры. */
  const stop = () => {
    stream.getTracks().forEach((track) => track.stop());
    if (player.srcObject === stream) player.srcObject = null;
  };
  try {
    signal.throwIfAborted();
    signal.addEventListener("abort", stop, { once: true });
    player.srcObject = stream;
    await player.play();
    while (!signal.aborted && stream.active) {
      const qr = await readQR(player);
      if (qr) return qr;
      await new Promise((resolve) => window.setTimeout(resolve, 300));
    }
  } finally {
    signal.removeEventListener("abort", stop);
    stop();
  }
}

/**
 * Показывает приглашение и позволяет подтвердить новое устройство.
 *
 * @param userId — Идентификатор пользователя.
 * @param code — Резервный код восстановления доступа.
 * @param rootKey — Открытый корневой ключ аккаунта.
 */
export function ApprovePairing({
  userId,
  code,
  rootKey,
}: {
  userId: string;
  rootKey: string;
  code: string;
}) {
  const [offer, setOffer] = useState<Approval>();
  const [busy, setBusy] = useState(false);
  const [sent, setSent] = useState(false);
  const [error, setError] = useState("");
  const [link, setLink] = useState(() =>
    location.hash.startsWith("#ms-request=") ||
    location.hash.startsWith("#ms-pair=")
      ? location.href
      : "",
  );
  const invitation = link.startsWith(location.origin + "/login#ms-invite=");
  useEffect(() => {
    if (!link) return;
    let timer: number;
    const controller = new AbortController();
    const { signal } = controller;
    const pairing = link.startsWith(offerURL);
    if (!invitation) history.replaceState(history.state, "", location.pathname);
    /** Проверяет поступление запроса по ссылке подключения. */
    async function poll() {
      try {
        if (link.length > 2048) throw new Error();
        const result = pairing
          ? await scanOffer(userId, string(bytes(link.slice(offerURL.length))))
          : await fetchRequest(link, signal);
        if (signal.aborted) return;
        setError("");
        if (!result) {
          timer = window.setTimeout(() => void poll(), 3000);
          return;
        }
        setOffer(result);
        setLink("");
      } catch (e) {
        if (!signal.aborted && !pairing && temporaryPollFailure(e)) {
          setError("Сервер временно недоступен. Повторяем проверку…");
          timer = window.setTimeout(() => void poll(), 5000);
          return;
        }
        if (!signal.aborted) {
          setError(
            "Код недействителен или уже истёк. Создайте новое приглашение.",
          );
          setLink("");
        }
      }
    }
    void poll();
    return () => {
      controller.abort();
      clearTimeout(timer);
    };
  }, [link, invitation, userId]);
  const approval = useRef<AbortController | null>(null);

  useEffect(
    () => () => {
      approval.current?.abort();
    },
    [userId, code],
  );

  /**
   * Подтверждает запрос и готовит историю к передаче.
   *
   * @param request — Запрос привязки устройства.
   */
  async function approve(request: Approval) {
    const controller = new AbortController();
    approval.current = controller;
    setBusy(true);
    try {
      if ("challenge" in request)
        await approveLogin(userId, code, request, controller.signal);
      else await approveOffer(userId, code, request.qr, controller.signal);
      if (!controller.signal.aborted) setSent(true);
    } catch (e) {
      if (!controller.signal.aborted)
        setError(
          e instanceof Error && e.message === "История превышает 64 МиБ."
            ? "История превышает 64 МиБ. Используйте обычный вход и восстановление доступа."
            : "Не удалось подтвердить подключение. Отсканируйте новый QR-код.",
        );
    } finally {
      if (!controller.signal.aborted) {
        setBusy(false);
        setOffer(undefined);
      }
    }
  }

  return (
    <div className="pairing">
      {link ? (
        <>
          {invitation ? (
            <>
              <p>
                Отсканируйте код камерой нового устройства. Адрес сервера
                определится автоматически. Приглашение действует пять минут.
              </p>
              <QRCodeSVG
                className="pairing-qr"
                value={link}
                marginSize={4}
                size={300}
                level="M"
                title="Приглашение на новое устройство"
              />
            </>
          ) : (
            <p role="status">Проверяем запрос…</p>
          )}
          <Button type="button" variant="outline" onClick={() => setLink("")}>
            Отменить
          </Button>
        </>
      ) : offer ? (
        <>
          <p>
            {"challenge" in offer
              ? "Разрешить вход в аккаунт и передать историю на"
              : "Передать историю и подключить"}{" "}
            устройство «<bdi>{offer.label}</bdi>»? Сервер —{" "}
            <bdi>{location.host}</bdi>.
          </p>
          <p>
            Сверьте код на обоих экранах. Подтверждайте подключение только
            своего устройства, которое сейчас перед вами.
          </p>
          <strong className="pairing-fingerprint">{offer.fingerprint}</strong>
          {busy && <p role="status">Подготавливаем зашифрованную историю…</p>}
          <div className="pairing-actions">
            <Button
              type="button"
              busy={busy}
              onClick={() => void approve(offer)}
            >
              Коды совпадают, подключить
            </Button>
            <Button
              type="button"
              variant="outline"
              disabled={busy}
              onClick={() => setOffer(undefined)}
            >
              Отменить
            </Button>
          </div>
        </>
      ) : (
        <>
          {sent && (
            <p role="status">
              Подтверждение отправлено. Дождитесь подключения на новом
              устройстве.
            </p>
          )}
          <Button
            type="button"
            onClick={() => {
              setSent(false);
              setError("");
              setLink(invitationURL(rootKey));
            }}
          >
            Подключить
          </Button>
        </>
      )}
      <ErrorNotice>{error}</ErrorNotice>
    </div>
  );
}
