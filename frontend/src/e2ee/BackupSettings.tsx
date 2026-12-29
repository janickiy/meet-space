import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { History, Trash2 } from "lucide-react";
import { Button, ErrorNotice } from "../components/ui";
import { SecurityRow } from "./SecurityRow";
import { importHistory } from "./backup";
import {
  backupStatus,
  deleteBackup,
  restoreBackup,
  setAutoBackup,
} from "./autoBackup";
import { listSync } from "./sync";
import type { Authority, Device } from "./devices";
import type { Operation } from "./EncryptionPanel";

export function BackupSettings({
  userId,
  auth,
  run,
  busy,
  active,
}: {
  userId: string;
  auth: Authority;
  run: Operation;
  busy: boolean;
  active: Device[];
}) {
  const [backup, setBackup] = useState<File>();
  const status = useQuery({
    queryKey: ["e2ee-backup-status", userId, auth.deviceId],
    queryFn: () => backupStatus(userId),
    refetchInterval: 30_000,
    retry: false,
  });
  const copies = useQuery({
    queryKey: ["e2ee-backups", userId, auth.deviceId],
    queryFn: ({ signal }) => listSync("backup", signal),
    refetchInterval: 60_000,
    retry: false,
  });
  const [pendingConsent, setPendingConsent] = useState<boolean>();
  const enabled = pendingConsent ?? !!status.data?.enabled;
  return (
    <SecurityRow
      icon={History}
      title="История сообщений"
      description={
        status.error || copies.error || status.data?.error
          ? "Не удалось проверить автокопирование"
          : status.isPending
            ? "Проверяем автокопирование…"
            : enabled
              ? "Автокопирование включено"
              : "Автокопирование выключено"
      }
      onClose={() => setBackup(undefined)}
    >
      <p>
        В копию входят сообщения из этого браузера и ключи вложений. Файлы
        остаются на сервере. Для восстановления нужны тот же сайт и аккаунт.
      </p>
      <label className="encryption-confirm">
        <input
          type="checkbox"
          checked={enabled}
          disabled={busy || !status.data}
          onChange={(e) => {
            const next = e.target.checked;
            setPendingConsent(next);
            void run(async (signal) => {
              try {
                await setAutoBackup(userId, next, signal);
              } finally {
                if (!signal.aborted)
                  await Promise.all([status.refetch(), copies.refetch()]);
                setPendingConsent(undefined);
              }
              return next
                ? "Автокопирование включено."
                : "Автокопирование выключено. Сохранённые копии остались на сервере.";
            }, false);
          }}
        />
        Разрешаю автоматически сохранять зашифрованную историю на сервере
        MeetSpace
      </label>
      <p className="muted">
        Пока MeetSpace открыт, браузер проверяет изменения раз в минуту. Для
        автоматической копии нужен архив меньше 19 МиБ. При отключении последняя
        копия сохраняется.
      </p>
      {status.data?.lastBackup && (
        <p>
          Последняя копия с этого браузера ·{" "}
          {new Date(status.data.lastBackup).toLocaleString("ru-RU")}
        </p>
      )}
      <ErrorNotice error={status.error || copies.error}>
        {status.data?.error || null}
      </ErrorNotice>
      {copies.data?.map((item) => (
        <div className="encryption-device" key={item.id}>
          <span>
            {active.find((d) => d.deviceId === item.deviceId)?.label ||
              "Прежнее устройство"}{" "}
            · {item.deviceId.slice(0, 8)}
            <br />
            {new Date(item.updatedAt).toLocaleString("ru-RU")}
          </span>
          <Button
            variant="outline"
            disabled={busy}
            onClick={() =>
              void run(async (signal) => {
                const n = await restoreBackup(userId, item, signal);
                return `Восстановлено сообщений — ${n}.`;
              })
            }
          >
            Восстановить
          </Button>
          <Button
            variant="outline"
            disabled={busy}
            aria-label="Удалить копию с сервера"
            title="Удалить копию с сервера"
            onClick={() => {
              if (
                window.confirm(
                  "Удалить эту резервную копию с сервера? Сообщения в браузере сохранятся.",
                )
              )
                void run(async (signal) => {
                  await deleteBackup(userId, item, signal);
                  return "Копия удалена.";
                });
            }}
          >
            <Trash2 size={16} />
          </Button>
        </div>
      ))}
      <details className="backup-import">
        <summary>Восстановить из файла .msbackup</summary>
        <label>
          Файл резервной копии
          <input
            type="file"
            accept=".msbackup"
            onChange={(e) => setBackup(e.target.files?.[0])}
          />
        </label>
        <Button
          variant="outline"
          disabled={busy || !backup}
          onClick={() =>
            void run(async () => {
              const n = await importHistory(
                userId,
                auth.rootKey,
                auth.code,
                backup!,
              );
              return `Восстановлено сообщений — ${n}.`;
            })
          }
        >
          Восстановить из файла
        </Button>
      </details>
    </SecurityRow>
  );
}
