import { useEffect, useState } from "react";
import { captureErrorMessage } from "./prejoinDevices";

/**
 * Предварительный просмотр только для локального использования. Каждому эффекту принадлежат свои треки, включая результаты позднего разрешения.
 *
 * @param kind — Вид устройства захвата или воспроизведения.
 * @param enabled — Включено ли действие.
 * @param deviceId — Идентификатор устройства.
 * @param noiseSuppression — Включить подавление шума.
 * @param onUnavailable — Обработчик недоступности микрофона или камеры.
 */
export function useCallPreview(
  kind: "audio" | "video",
  enabled: boolean,
  deviceId: string,
  noiseSuppression: boolean,
  onUnavailable: () => void,
) {
  const [stream, setStream] = useState<MediaStream>();
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(false);
  useEffect(() => {
    setStream(undefined);
    setLoading(enabled);
    if (!enabled) return;
    let disposed = false;
    let owned: MediaStream | undefined;
    /** Обрабатывает завершение захвата перед звонком. */
    const ended = () => {
      if (!disposed) onUnavailable();
    };
    /** Запрашивает поток предварительного просмотра. */
    const capture = async () => {
      setError("");
      try {
        /**
         * Учитывает выбранное устройство при запросе потока.
         *
         * @param preferred — Использовать предпочтительные устройства.
         */
        const constraints = (preferred: string): MediaStreamConstraints => ({
          audio: kind === "audio" && {
            ...(preferred ? { deviceId: { exact: preferred } } : {}),
            echoCancellation: true,
            noiseSuppression,
            autoGainControl: true,
          },
          video: kind === "video" && {
            ...(preferred ? { deviceId: { exact: preferred } } : {}),
            width: { ideal: 1280 },
            height: { ideal: 720 },
            frameRate: { ideal: 30, max: 30 },
          },
        });
        try {
          owned = await navigator.mediaDevices.getUserMedia(
            constraints(deviceId),
          );
        } catch (cause) {
          if (disposed) return;
          if (
            !deviceId ||
            !(cause instanceof DOMException) ||
            !["NotFoundError", "OverconstrainedError"].includes(cause.name)
          )
            throw cause;
          owned = await navigator.mediaDevices.getUserMedia(constraints(""));
        }
        if (disposed) {
          owned.getTracks().forEach((track) => track.stop());
          return;
        }
        owned
          .getTracks()
          .forEach((track) => track.addEventListener("ended", ended));
        setStream(owned);
      } catch (cause) {
        if (!disposed) {
          setError(captureErrorMessage(cause, kind));
          onUnavailable();
        }
      } finally {
        if (!disposed) setLoading(false);
      }
    };
    /** Освобождает дорожки предварительного просмотра. */
    const release = () => {
      disposed = true;
      owned?.getTracks().forEach((track) => {
        track.removeEventListener("ended", ended);
        track.stop();
      });
    };
    window.addEventListener("pagehide", release);
    void capture();
    return () => {
      release();
      window.removeEventListener("pagehide", release);
    };
  }, [kind, enabled, deviceId, noiseSuppression, onUnavailable]);
  return {
    stream: enabled ? stream : undefined,
    error,
    loading: enabled && loading,
  };
}
