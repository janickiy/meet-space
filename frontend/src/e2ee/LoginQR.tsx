import { useEffect, useRef, useState } from "react";
import { QRCodeSVG } from "qrcode.react";
import { Button, ErrorNotice } from "../components/ui";
import { useAuth } from "../auth";
import { readCamera, readFile } from "./Pairing";
import {
  beginLogin,
  previewLogin,
  temporaryPollFailure,
  finishLogin,
  readLink,
  type ApprovedLogin,
  type LoginAttempt,
} from "./qrLogin";
import "./pairing.css";

/** Управляет входом по QR-коду на новом устройстве. */
export default function LoginQR() {
  const auth = useAuth();
  const video = useRef<HTMLVideoElement>(null);
  const input = useRef<HTMLInputElement>(null);
  const task = useRef<AbortController | null>(null);
  const [camera, setCamera] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [attempt, setAttempt] = useState<LoginAttempt>();
  const [approval, setApproval] = useState<ApprovedLogin>();
  const [invite, setInvite] = useState<{ url: string; origin: string }>();
  /**
   * Проверяет считанную ссылку перед началом входа.
   *
   * @param link — Ссылка для перехода.
   */
  function inspect(link: string) {
    const value = readLink(link);
    if (!value.inviting) throw new Error();
    setInvite({ url: link, origin: value.origin });
  }
  useEffect(() => {
    if (location.hash.startsWith("#ms-invite=")) {
      try {
        inspect(location.href);
      } catch {
        setError("Приглашение недействительно или истекло.");
      }
      history.replaceState(history.state, "", location.pathname);
    }
    return () => task.current?.abort();
  }, []);
  /**
   * Прерывает попытку входа и освобождает камеру.
   *
   * @param message — Текст уведомления после остановки.
   */
  function cancel(message = "") {
    task.current?.abort();
    setBusy(false);
    setCamera(false);
    setError(message);
    setAttempt(undefined);
    setApproval(undefined);
    setInvite(undefined);
  }
  /**
   * Распознаёт приглашение с камеры или из файла.
   *
   * @param file — Снимок QR-кода.
   */
  async function scan(file?: File) {
    cancel();
    const controller = new AbortController();
    task.current = controller;
    setBusy(true);
    try {
      if (!file) {
        setCamera(true);
        await new Promise((resolve) => requestAnimationFrame(resolve));
      }
      controller.signal.throwIfAborted();
      const link = file
        ? await readFile(file)
        : await readCamera(video.current, controller.signal);
      controller.signal.throwIfAborted();
      if (!link) throw new Error();
      inspect(link);
      setCamera(false);
      setBusy(false);
    } catch {
      if (!controller.signal.aborted)
        cancel(
          "Откройте приглашение в настройках шифрования доверенного устройства. Разрешите доступ к камере или загрузите снимок кода.",
        );
    }
  }
  /**
   * Начинает попытку входа и показывает код сверки.
   *
   * @param url — Ссылка приглашения с доверенного устройства.
   */
  async function start(url = "") {
    cancel();
    const controller = new AbortController();
    task.current = controller;
    setBusy(true);
    try {
      const data = await beginLogin(url, controller.signal);
      if (!controller.signal.aborted) {
        setAttempt(data);
        setBusy(false);
      }
    } catch {
      if (!controller.signal.aborted)
        cancel(
          "Не удалось создать запрос. Проверьте адрес сервера и повторите попытку.",
        );
    }
  }
  useEffect(() => {
    if (!attempt) return;
    const controller = new AbortController();
    const { signal } = controller;
    let timer: number;
    const expiry = window.setTimeout(
      () => cancel("Срок действия кода истёк. Создайте новый запрос."),
      attempt.details.expires - Date.now(),
    );
    /**
     * Проверяет подтверждение входа на доверенном устройстве.
     *
     * @param value — Текущая попытка входа.
     */
    async function check(value: LoginAttempt) {
      try {
        const approved = await previewLogin(value, signal);
        if (signal.aborted) return;
        setError("");
        if (approved) setApproval(approved);
        else timer = window.setTimeout(() => void check(value), 3000);
      } catch (e) {
        if (!signal.aborted && temporaryPollFailure(e)) {
          setError("Сервер временно недоступен. Повторяем проверку…");
          timer = window.setTimeout(() => void check(value), 5000);
          return;
        }
        if (!signal.aborted)
          cancel("Подтверждение не удалось проверить. Создайте новый запрос.");
      }
    }
    timer = window.setTimeout(() => void check(attempt), 2000);
    return () => {
      controller.abort();
      clearTimeout(timer);
      clearTimeout(expiry);
    };
  }, [attempt]);
  /**
   * Завершает вход после сверки данных подтверждения.
   *
   * @param data — Данные подтверждения от доверенного устройства.
   */
  async function finish(data: ApprovedLogin) {
    setBusy(true);
    try {
      const current = task.current!;
      await auth.loginQR((signal) =>
        finishLogin(data, AbortSignal.any([signal, current.signal])),
      );
    } catch (e) {
      if (!task.current?.signal.aborted)
        cancel(
          e instanceof Error && e.message.startsWith("Это устройство")
            ? e.message
            : "Не удалось завершить вход. Проверьте доступ к аккаунту или войдите обычным способом.",
        );
    }
  }
  return (
    <section
      className="pairing login-pairing"
      aria-label="Подключение устройства"
    >
      {attempt ? (
        <>
          {approval ? (
            <>
              <p>
                Войти как <bdi>{approval.payload.email}</bdi> на сервере{" "}
                <bdi>{location.host}</bdi> и синхронизировать историю?
              </p>
              <Button
                type="button"
                busy={busy}
                onClick={() => void finish(approval)}
              >
                Подтвердить вход
              </Button>
            </>
          ) : (
            <>
              {!attempt.rootKey && (
                <>
                  <p>
                    Наведите камеру доверенного устройства на код и откройте
                    ссылку в браузере, где вы вошли в MeetSpace.
                  </p>
                  <QRCodeSVG
                    value={attempt.qr}
                    title="QR-код входа"
                    className="pairing-qr"
                    size={300}
                    level="M"
                    marginSize={4}
                  />
                </>
              )}
              <p role="status">
                Сверьте код на обоих экранах и подтвердите вход на доверенном
                устройстве. Сервер — <bdi>{location.host}</bdi>.
              </p>
              <strong className="pairing-fingerprint">
                {attempt.fingerprint}
              </strong>
              <small>
                Действует до{" "}
                {new Date(attempt.details.expires).toLocaleTimeString("ru-RU")}
              </small>
            </>
          )}
        </>
      ) : invite ? (
        <>
          <p>
            Запросить вход на сервер <bdi>{invite.origin}</bdi>? Продолжайте,
            только если вы узнали адрес своей организации.
          </p>
          <Button
            type="button"
            onClick={() =>
              invite.origin === location.origin
                ? void start(invite.url)
                : location.assign(invite.url)
            }
          >
            Продолжить
          </Button>
        </>
      ) : busy ? (
        camera ? (
          <video
            ref={video}
            className="pairing-camera"
            muted
            playsInline
            aria-label="Сканирование приглашения"
          />
        ) : (
          <p role="status">Создаём запрос…</p>
        )
      ) : (
        <>
          <div className="pairing-actions">
            <Button
              type="button"
              variant="outline"
              onClick={() => void start()}
            >
              Вход по QR-коду
            </Button>
            <Button type="button" variant="outline" onClick={() => void scan()}>
              Сканировать приглашение
            </Button>
          </div>
          <button
            type="button"
            className="link"
            onClick={() => input.current?.click()}
          >
            Загрузить снимок приглашения
          </button>
          <input
            hidden
            ref={input}
            type="file"
            accept="image/png,image/jpeg,image/webp"
            onChange={(event) => {
              const file = event.target.files?.[0];
              event.target.value = "";
              if (file) void scan(file);
            }}
          />
        </>
      )}
      {(attempt || busy || invite) && (
        <Button
          type="button"
          variant="outline"
          disabled={!!approval && busy}
          onClick={() => cancel()}
        >
          Отменить
        </Button>
      )}
      <ErrorNotice>{error}</ErrorNotice>
    </section>
  );
}
