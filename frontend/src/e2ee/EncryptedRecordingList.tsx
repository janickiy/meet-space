import { useEffect, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { LockKeyhole, Play, Trash2 } from "lucide-react";
import { formatDate } from "../utils";
import { formatRecordingSize } from "../recordingPresentation";
import { Button, ErrorNotice } from "../components/ui";
import {
  listRecordings,
  listLocalRecordings,
  openRecording,
  removeRecording,
  type EncryptedRecording,
} from "./encryptedRecordings";
import "./encrypted-recordings.css";

/**
 * Показывает защищённую запись с доступными действиями.
 *
 * @param userId — Идентификатор пользователя.
 * @param item — Сведения о зашифрованной записи.
 */
function Recording({
  userId,
  item,
}: {
  userId: string;
  item: EncryptedRecording;
}) {
  const client = useQueryClient();
  const [confirm, setConfirm] = useState(false);
  const [pending, setPending] = useState(false);
  const [progress, setProgress] = useState(0);
  const [source, setSource] = useState("");
  const [error, setError] = useState("");
  const job = useRef<AbortController | null>(null);
  useEffect(
    () => () => {
      job.current?.abort();
      if (source) URL.revokeObjectURL(source);
    },
    [source],
  );
  /** Загружает и открывает запись для воспроизведения. */
  async function play() {
    const controller = new AbortController();
    job.current = controller;
    setError("");
    setPending(true);
    setProgress(0);
    try {
      const data = await openRecording(
        userId,
        item,
        controller.signal,
        setProgress,
      );
      if (!controller.signal.aborted) setSource(URL.createObjectURL(data));
    } catch (e) {
      if (!controller.signal.aborted)
        setError(
          e instanceof Error &&
            /^(Для просмотра|Это устройство)/.test(e.message)
            ? e.message
            : "Не удалось загрузить запись или проверить её целостность.",
        );
    } finally {
      setPending(false);
    }
  }
  /** Запрашивает подтверждение удаления записи. */
  async function erase() {
    setError("");
    setPending(true);
    try {
      await removeRecording(item);
      setSource("");
      await client.invalidateQueries({
        queryKey: ["encrypted-recordings", userId],
      });
    } catch {
      setError("Не удалось удалить запись.");
    } finally {
      setPending(false);
      setConfirm(false);
    }
  }
  return (
    <article>
      <div>
        <h3>
          {item.title}
          {item.local ? " · В этом браузере" : ""}
        </h3>
        <p>
          {formatDate(item.createdAt)} ·{" "}
          {item.status === "interrupted"
            ? "Запись прервана"
            : item.status === "recording"
              ? "Идёт запись"
              : formatRecordingSize(item.size)}
        </p>
      </div>
      {confirm ? (
        <>
          <span>
            {"Удалить эту запись " +
              (item.local ? "из этого браузера?" : "для всех?")}
          </span>
          <Button
            type="button"
            variant="danger"
            busy={pending}
            onClick={() => void erase()}
          >
            Удалить
          </Button>
          <Button
            type="button"
            variant="outline"
            disabled={pending}
            onClick={() => setConfirm(false)}
          >
            Отмена
          </Button>
        </>
      ) : (
        <>
          {item.status === "ready" &&
            (source ? (
              <Button
                type="button"
                variant="outline"
                onClick={() => setSource("")}
              >
                Закрыть
              </Button>
            ) : pending ? (
              <Button
                type="button"
                variant="outline"
                onClick={() => job.current?.abort()}
              >
                Отменить · {progress}%
              </Button>
            ) : (
              <Button type="button" onClick={() => void play()}>
                <Play size={16} />
                Смотреть
              </Button>
            ))}
          {item.userId === userId && item.status !== "recording" && (
            <Button
              type="button"
              variant="danger"
              disabled={pending}
              onClick={() => {
                setError("");
                setConfirm(true);
              }}
            >
              <Trash2 size={16} />
              Удалить
            </Button>
          )}
        </>
      )}
      {source && (
        <video controls playsInline src={source} aria-label={item.title} />
      )}
      <ErrorNotice>{error}</ErrorNotice>
    </article>
  );
}

/**
 * Выводит доступные зашифрованные записи.
 *
 * @param userId — Идентификатор пользователя.
 */
export default function EncryptedRecordingList({ userId }: { userId: string }) {
  const local = useQuery({
    queryKey: ["encrypted-recordings", userId, "local"],
    /** Читает список локальных записей. */
    queryFn: () => listLocalRecordings(userId),
    retry: false,
  });
  const query = useQuery({
    queryKey: ["encrypted-recordings", userId],
    /**
     * Загружает список записей с сервера.
     *
     * @param signal — Сигнал отмены операции.
     */
    queryFn: ({ signal }) => listRecordings(signal),
    retry: false,
    /**
     * Включает опрос, пока запись ещё идёт.
     *
     * @param state — Запрос списка записей с последними данными.
     */
    refetchInterval: (state) =>
      state.state.data?.some((item) => item.status === "recording")
        ? 5000
        : false,
  });
  if (query.isError && !local.data?.length)
    return (
      <ErrorNotice>
        Не удалось загрузить список записей со сквозным шифрованием.
      </ErrorNotice>
    );
  const items = [...(local.data ?? []), ...(query.data ?? [])];
  if (!items.length) return null;
  return (
    <section
      className="encrypted-recording-list"
      aria-label="Записи со сквозным шифрованием"
    >
      <h2>
        <LockKeyhole size={18} /> Записи со сквозным шифрованием
      </h2>
      <p>
        Открываются на устройствах, которым организатор предоставил доступ при
        начале записи.
      </p>
      {query.isError && (
        <ErrorNotice>Список записей с сервера недоступен.</ErrorNotice>
      )}
      {items.map((item) => (
        <Recording key={item.id} item={item} userId={userId} />
      ))}
    </section>
  );
}
