import { useState, useRef, useEffect } from "react";
import { skipToken, useQuery, useQueryClient } from "@tanstack/react-query";
import { LockKeyhole, ShieldCheck, ShieldAlert } from "lucide-react";
import { api, ApiError, chatIsProtected } from "../api";
import type { PersonalConversation } from "../types";
import { Button, ErrorNotice } from "../components/ui";
import { authority, directory, fingerprint, type Authority } from "./devices";
import { deviceChanged, ensureDevice } from "./bootstrap";
import { activateChat } from "./mls";
import { DevicesPanel } from "./DevicesPanel";
import { RecoverySettings } from "./RecoverySettings";
import "./encryption.css";

export type Operation = (
  action: (signal: AbortSignal) => Promise<string>,
  refresh?: boolean,
) => Promise<void>;
/**
 * Преобразует ошибку управления ключами в текст для пользователя.
 *
 * @param e — Перехваченное исключение.
 */
function reason(e: unknown) {
  if (
    e instanceof ApiError ||
    (e instanceof Error && /^[А-ЯЁ]/.test(e.message))
  )
    return e.message;
  if (e instanceof DOMException && e.name === "NotAllowedError")
    return "Подтверждение отменено или ключ доступа недоступен на устройстве.";
  return "Не удалось выполнить операцию. Проверьте подключение и поддержку шифрования в браузере.";
}

/**
 * Показывает защиту чата, восстановление доступа или список устройств.
 *
 * @param userId — Идентификатор пользователя.
 * @param conversation — Сведения о текущей переписке.
 * @param section — Выбранный раздел настроек.
 * @param onOpenEncryption — Открытие раздела восстановления доступа.
 */
export default function EncryptionPanel({
  userId,
  conversation,
  section = "encryption",
  onOpenEncryption,
}: {
  userId: string;
  conversation?: PersonalConversation;
  section?: "encryption" | "devices";
  onOpenEncryption?: () => void;
}) {
  const client = useQueryClient();
  const transfer = useQuery<string>({
    queryKey: ["e2ee-transfer", userId],
    queryFn: skipToken,
  });
  const chatId = conversation?.id;
  const [confirm, setConfirm] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [management, setManagement] = useState<Authority>();
  const actionRef = useRef<AbortController | null>(null);
  useEffect(
    () => () => {
      actionRef.current?.abort();
    },
    [userId],
  );
  const query = useQuery({
    queryKey: ["e2ee-settings", userId, chatId, section],
    gcTime: 0,
    staleTime: 0,
    refetchInterval: section === "devices" ? 15_000 : false,
    retry: false,
    /**
     * Проверяет устройство и собирает данные выбранного раздела.
     *
     * @param signal — Сигнал отмены операции.
     */
    queryFn: async ({ signal }) => {
      const { list, connected } = await ensureDevice(userId, signal);
      const active = list.devices.filter((d) => !d.revokedAt);
      const roster = chatId ? await directory(chatId, signal) : undefined;
      const peers =
        conversation?.type === "group"
          ? (await api.groupMembers(conversation.id, signal)).items
          : conversation
            ? [conversation.peer]
            : [];
      const members = await Promise.all(
        (roster?.members || []).map(async (member) => ({
          userId: member.userId,
          rootKey: member.rootKey,
          name:
            member.userId === userId
              ? "Вы"
              : peers.find((p) => p.id === member.userId)?.displayName ||
                member.userId,
          devices: member.devices?.length || 0,
          fingerprint: member.rootKey ? await fingerprint(member.rootKey) : "",
        })),
      );
      return {
        active,
        connected,
        rootKey: list.rootKey,
        canManage: !!connected && !!(await authority(userId)),
        members,
        enabled: roster?.enabled || false,
      };
    },
  });

  const currentId = query.data?.connected?.deviceId;
  const canManage = query.data?.canManage;
  useEffect(() => {
    let mounted = true;
    if (canManage)
      void authority(userId)
        .then((saved) => {
          if (mounted) setManagement(saved);
        })
        .catch((e) => {
          if (mounted) setError(reason(e));
        });
    else setManagement(undefined);
    return () => {
      mounted = false;
    };
  }, [userId, currentId, canManage]);
  useEffect(() => {
    if (!query.data || query.error) return;
    const state = currentId ? "connected" : "pair";
    if (client.getQueryData(["e2ee-state", userId]) !== state)
      void deviceChanged(client, userId, state);
  }, [query.data, query.error, client, userId, currentId]);
  /**
   * Выполняет операцию с возможностью отмены и обновления зависимых данных.
   *
   * @param action — Операция с поддержкой отмены и сообщением о результате.
   * @param refresh — Обновить связанные данные по завершении.
   */
  const run: Operation = async (action, refresh = true) => {
    if (actionRef.current) return;
    setError("");
    setNotice("");
    setBusy(true);
    const controller = new AbortController();
    actionRef.current = controller;
    try {
      const message = await action(controller.signal);
      if (controller.signal.aborted) return;
      if (refresh) {
        await Promise.all(
          [
            "e2ee-settings",
            "e2ee-recovery",
            "e2ee-waiting",
            "e2ee-reminder",
          ].map((key) => client.invalidateQueries({ queryKey: [key, userId] })),
        );
        if (controller.signal.aborted) return;
        await deviceChanged(
          client,
          userId,
          client.getQueryData(["e2ee-state", userId]) || "connected",
        );
        window.dispatchEvent(new Event("meetspace-device-changed"));
      }
      setNotice(message);
    } catch (e) {
      if (!controller.signal.aborted) setError(reason(e));
    } finally {
      actionRef.current = null;
      setBusy(false);
    }
  };
  if (!query.data || query.error)
    return (
      <div>
        <ErrorNotice>{query.error ? reason(query.error) : null}</ErrorNotice>
        {query.isPending ? (
          <p role="status">Проверяем устройства…</p>
        ) : (
          <Button variant="outline" onClick={() => void query.refetch()}>
            Повторить
          </Button>
        )}
      </div>
    );
  const { active, connected, rootKey, members, enabled } = query.data;
  const missing = members.filter((m) => !m.devices);
  const auth =
    canManage &&
    currentId === management?.deviceId &&
    management?.rootKey === rootKey
      ? management
      : undefined;
  const feedback = (
    <>
      {transfer.data && <p role="status">{transfer.data}</p>}
      {busy && <p role="status">Выполняем операцию…</p>}
      {notice && (
        <p className="security-notice" role="status">
          {notice}
        </p>
      )}
      <ErrorNotice>{error || null}</ErrorNotice>
    </>
  );
  if (section === "devices")
    return (
      <div className="encryption-panel devices-panel">
        <DevicesPanel
          userId={userId}
          rootKey={rootKey}
          active={active}
          currentId={currentId}
          auth={auth}
          busy={busy || (!!canManage && !auth)}
          run={run}
          onOpenEncryption={onOpenEncryption}
        />
        {feedback}
      </div>
    );
  const protectedHere = !!connected && (!chatId || enabled);
  const StatusIcon = protectedHere
    ? ShieldCheck
    : connected
      ? LockKeyhole
      : ShieldAlert;
  return (
    <div className="encryption-panel">
      <div className={`security-status${protectedHere ? " is-protected" : ""}`}>
        <StatusIcon size={34} strokeWidth={1.7} aria-hidden="true" />
        <div>
          <strong>
            {!connected
              ? "Подключите этот браузер"
              : !chatId
                ? "Этот браузер подключён"
                : enabled
                  ? "Сквозное шифрование включено"
                  : "Защитите новые сообщения"}
          </strong>
          <p>
            {!connected
              ? "Подтвердите устройство или восстановите доступ, чтобы читать зашифрованные сообщения."
              : !chatId
                ? "Веб-версия автоматически шифрует сообщения и файлы в новых личных и групповых чатах. Защита пока экспериментальная."
                : enabled
                  ? "Сообщения и файлы, отправленные после включения защиты, доступны только участникам чата."
                  : "После включения защиты старые сообщения и файлы сохранят прежний формат."}
          </p>
        </div>
      </div>
      {enabled && !!missing.length && connected && (
        <p role="status">
          Ожидаем подключения устройств у{" "}
          {missing.map((m) => m.name).join(", ")}.
        </p>
      )}
      {chatId && (
        <>
          <details
            className="encryption-members"
            open={!enabled && !!connected}
          >
            <summary>Участники и отпечатки ключей</summary>
            <p>
              Сверьте отпечатки с собеседниками по другому каналу. При первом
              подключении браузер запомнит ключи.
            </p>
            {members.map((m) => (
              <div key={m.userId} className="encryption-member">
                <strong>{m.name}</strong> ·{" "}
                {m.devices
                  ? `Устройств ${m.devices}`
                  : "Устройства не подключены"}
                {m.fingerprint && <code>{m.fingerprint}</code>}
              </div>
            ))}
            <Button
              variant="outline"
              disabled={busy}
              onClick={() => void query.refetch()}
            >
              Обновить список
            </Button>
          </details>
          {!enabled &&
            connected &&
            (conversation.type === "group" &&
            conversation.myRole === "member" ? (
              <p>
                Включить шифрование может владелец или администратор группы.
              </p>
            ) : missing.length ? (
              <p role="status">
                Ожидаем подключения устройств у{" "}
                {missing.map((m) => m.name).join(", ")}.
              </p>
            ) : (
              <>
                <label className="encryption-confirm">
                  <input
                    type="checkbox"
                    checked={confirm}
                    onChange={(e) => setConfirm(e.target.checked)}
                  />
                  Я понимаю, что отключить шифрование будет нельзя. Старые
                  клиенты не смогут читать и отправлять новые сообщения.
                </label>
                <Button
                  disabled={!confirm || busy}
                  onClick={() =>
                    void run(async () => {
                      await activateChat(
                        userId,
                        chatId,
                        new Map(members.map((m) => [m.userId, m.rootKey])),
                      );
                      chatIsProtected(chatId, true);
                      return "Сквозное шифрование включено.";
                    })
                  }
                >
                  <ShieldCheck size={18} />
                  Включить шифрование
                </Button>
              </>
            ))}
        </>
      )}

      {!canManage || auth ? (
        <RecoverySettings
          key={currentId || "pending"}
          userId={userId}
          connected={!!connected}
          rootKey={rootKey}
          active={active}
          inChat={!!chatId}
          auth={auth}
          run={run}
          busy={busy}
        />
      ) : (
        <p role="status">Открываем хранилище…</p>
      )}
      {feedback}
    </div>
  );
}
