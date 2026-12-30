import { useEffect, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Circle, Square } from "lucide-react";
import { Button, ErrorNotice } from "../components/ui";
import type { Participant } from "../types";
import type { MediaView } from "../media";
import { currentDevice } from "./devices";
import {
  beginRecording,
  listRecordings,
  removeRecording,
  type Audience,
} from "./encryptedRecordings";
import { recordingMixer } from "./recordingMixer";
import "./encrypted-recordings.css";

type Props = {
  media: MediaView;
  conferenceId: string;
  userId: string;
  isOwner: boolean;
  participants?: Participant[];
};
type State = "off" | "confirm" | "preparing" | "recording" | "finishing";
const failure = "Запись прервана. Проверьте соединение и список записей.";
/**
 * Управляет записью защищённой конференции в браузере.
 *
 * @param media — Медиапотоки и управление ими.
 * @param conferenceId — Идентификатор конференции.
 * @param userId — Идентификатор пользователя.
 * @param isOwner — Является ли пользователь организатором встречи.
 * @param participants — Участники конференции.
 */
export function EncryptedRecordingControls({
  media,
  conferenceId,
  userId,
  isOwner,
  participants = [],
}: Props) {
  const [state, setState] = useState<State>("off");
  const [audience, setAudience] = useState<Audience>("owner");
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const client = useQueryClient();
  const view = useRef(media);
  const active = useRef<{ stop: () => void } | null>(null);
  const mounted = useRef(false);
  const query = useQuery({
    queryKey: ["encrypted-recordings", userId, conferenceId],
    /**
     * Запрашивает записи текущей конференции.
     *
     * @param signal — Сигнал отмены операции.
     */
    queryFn: ({ signal }) => listRecordings(signal, conferenceId),
    enabled: !!userId,
    retry: false,
    refetchInterval: 2500,
    refetchIntervalInBackground: true,
  });
  const capturing = query.data?.some((r) => r.status === "recording");
  const ready = !!userId && media.active && media.e2ee && media.encryptionReady;
  useEffect(() => {
    view.current = media;
    if (!media.active || !media.e2ee || !isOwner) active.current?.stop();
  }, [media, isOwner]);
  useEffect(() => {
    mounted.current = true;
    /** Останавливает активную запись. */
    const stop = () => active.current?.stop();
    window.addEventListener("pagehide", stop);
    return () => {
      mounted.current = false;
      window.removeEventListener("pagehide", stop);
      stop();
    };
  }, [userId, conferenceId]);

  /** Готовит медиапотоки и запускает зашифрованную запись. */
  async function start() {
    if (!ready || capturing || !isOwner || active.current) return;
    const controller = new AbortController();
    const { signal } = controller;
    setError("");
    setNotice("");
    setState("preparing");
    let mixer: ReturnType<typeof recordingMixer> | undefined;
    let stopped = false;
    let cleanup: (() => Promise<void>) | undefined;
    let heartbeat: number | undefined;
    let renewal: Promise<void> | undefined;
    const local = audience === "local";
    const session = {
      /** Завершает захват и освобождает ресурсы записи. */
      stop() {
        if (stopped) return;
        stopped = true;
        if (mixer?.recorder.state === "recording") {
          if (mounted.current) setState("finishing");
          mixer.recorder.stop();
        } else controller.abort();
      },
    };
    active.current = session;
    try {
      mixer = recordingMixer(() => view.current);
      await mixer.resume();
      const device = await currentDevice(userId);
      if (!device) throw new Error();
      const { getMediaDevices } = await import("./mediaKeys");
      const peers = await getMediaDevices(conferenceId);
      const hosts = participants
        .filter((p) => p.role === "co_host" && p.status === "joined")
        .map((p) => p.userId);
      const targets = peers.filter(
        (p) =>
          (p.userId === userId && (!local || p.deviceId === device.deviceId)) ||
          audience === "participants" ||
          (audience === "hosts" && hosts.includes(p.userId)),
      );
      const upload = await beginRecording(
        conferenceId,
        device,
        mixer.mime,
        targets,
        audience,
        signal,
      );
      if (upload.renew) {
        /** Дожидается обновления записи и удаляет незавершённую загрузку. */
        cleanup = async () => {
          await renewal;
          await removeRecording(upload.item);
        };
        heartbeat = window.setInterval(() => {
          if (renewal || stopped) return;
          renewal = upload.renew!()
            .then(() => {})
            .catch(() => {
              if (mounted.current)
                setError(
                  "Статус записи недоступен. Локальная запись остановлена.",
                );
              session.stop();
            })
            .finally(() => {
              renewal = undefined;
            });
        }, 30_000);
      }
      void query.refetch();
      // Publish the recording indicator before capturing the first sample.
      await new Promise((resolve) => window.setTimeout(resolve, 3000));
      if (signal.aborted || !view.current.encryptionReady) {
        cleanup = undefined;
        await upload.cancel();
        signal.throwIfAborted();
        throw new Error();
      }
      const capture = mixer;
      await new Promise<void>((resolve, reject) => {
        let queue = Promise.resolve();
        let buffered = 0;
        /** Прерывает запись при ошибке обработки. */
        function fail() {
          session.stop();
          controller.abort();
          reject(new Error(failure));
        }
        /**
         * Ставит непустой фрагмент записи в очередь на шифрование.
         *
         * @param event — Данные очередного фрагмента от MediaRecorder.
         */
        capture.recorder.ondataavailable = (event) => {
          if (!event.data.size || signal.aborted) return;
          buffered += event.data.size;
          if (buffered > 32 * 1024 * 1024) {
            fail();
            return;
          }
          queue = queue
            .then(() => upload.append(event.data))
            .then(() => {
              buffered -= event.data.size;
            })
            .catch(fail);
        };
        capture.recorder.onerror = fail;
        /** Завершает запись, дождавшись обработки последних фрагментов. */
        capture.recorder.onstop = () => {
          void queue.then(() => {
            if (!signal.aborted) resolve();
          });
        };
        capture.start(fail);
        setState("recording");
      });
      mixer.close();
      mixer = undefined;
      await upload.finish();
      if (mounted.current)
        setNotice(
          local
            ? "Зашифрованная запись сохранена в этом браузере в разделе «Записи»."
            : "Зашифрованная запись сохранена в разделе «Записи».",
        );
    } catch (e) {
      if (
        mounted.current &&
        !(e instanceof DOMException && e.name === "AbortError")
      )
        setError(
          e instanceof Error &&
            /^(Запись недоступна|Дождитесь проверки устройств|Достигнут предел размера записи)/.test(
              e.message,
            )
            ? e.message
            : failure,
        );
    } finally {
      clearInterval(heartbeat);
      mixer?.close();
      await cleanup?.().catch(() => {});
      if (active.current === session) {
        active.current = null;
        if (mounted.current) setState("off");
      }
      void client.invalidateQueries({
        queryKey: ["encrypted-recordings", userId],
      });
    }
  }

  return (
    <div className="encrypted-recording-controls">
      {(capturing || state === "recording") && (
        <strong role="status">
          <Circle size={12} fill="currentColor" /> Идёт зашифрованная запись
        </strong>
      )}
      {query.isError && (
        <span role="alert">Не удалось проверить статус записи</span>
      )}
      {isOwner && state === "off" && ready && !capturing && query.isSuccess && (
        <Button
          variant="outline"
          type="button"
          onClick={() => {
            setState("confirm");
            setNotice("");
            setError("");
          }}
        >
          Записать встречу
        </Button>
      )}
      {isOwner && state === "confirm" && (
        <div className="encrypted-recording-setup">
          <p>
            Получите согласие участников. Вкладка записывает звук, видео и показ
            экрана. Оставьте её открытой до сохранения.{" "}
            {audience === "local"
              ? "На сервер передаётся только статус записи. Очистка данных сайта удалит запись."
              : "На сервер уйдёт зашифрованная запись."}
          </p>
          <label>
            Где сохранить запись и кому открыть доступ на подключённых сейчас
            устройствах
            <select
              value={audience}
              onChange={(e) => setAudience(e.target.value as Audience)}
            >
              <option value="local">В этом браузере · только мне</option>
              <option value="owner">На сервере · только мне</option>
              <option value="hosts">На сервере · мне и соорганизаторам</option>
              <option value="participants">На сервере · всем участникам</option>
            </select>
          </label>
          <Button
            type="button"
            disabled={!ready || capturing || !query.isSuccess}
            onClick={() => void start()}
          >
            Начать запись
          </Button>
          <Button
            type="button"
            variant="outline"
            onClick={() => setState("off")}
          >
            Отмена
          </Button>
        </div>
      )}
      {(state === "recording" || state === "preparing") && (
        <Button
          type="button"
          variant="danger"
          onClick={() => active.current?.stop()}
        >
          <Square size={14} />
          {state === "recording" ? "Остановить запись" : "Отменить запуск"}
        </Button>
      )}
      {state === "finishing" && <span role="status">Сохраняем запись…</span>}
      {notice && <span role="status">{notice}</span>}
      <ErrorNotice>{error}</ErrorNotice>
    </div>
  );
}
