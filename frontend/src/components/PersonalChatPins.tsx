import { useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ChevronRight, Pin, PinOff } from "lucide-react";
import { api, ApiError } from "../api";
import { useAuth } from "../auth";
import { formatDate } from "../utils";
import type { ChatMessage } from "../types";
import { ErrorNotice, Modal } from "./ui";

/**
 * Загружает закреплённые сообщения и управляет закреплением.
 *
 * @param scopeId — Идентификатор чата или конференции.
 * @param enabled — Включено ли действие.
 */
export function usePersonalChatPins(scopeId: string, enabled: boolean) {
  const { user } = useAuth();
  const client = useQueryClient();
  const queryKey = ["personal-chat-pins", scopeId, user?.id];
  const query = useQuery({
    queryKey,
    /**
     * Запрашивает закреплённые сообщения чата.
     *
     * @param signal — Сигнал отмены операции.
     */
    queryFn: async ({ signal }) => {
      const page = await api.personalChatPins(scopeId, signal);
      if (!user || !page.items.some((item) => item.ciphertext)) return page;
      const { decryptRows } = await import("../e2ee/chat");
      return {
        ...page,
        items: await decryptRows(user.id, scopeId, page.items),
      };
    },
    enabled,
    refetchInterval: enabled ? 15000 : false,
    /**
     * Проверяет допустимость повторного запроса закреплений.
     *
     * @param failures — Число неудачных попыток запроса.
     * @param error — Ошибка операции.
     */
    retry: (failures, error) =>
      !(error instanceof ApiError && [403, 404].includes(error.status)) &&
      failures < 2,
  });
  const [announcement, setAnnouncement] = useState("");
  const mutation = useMutation({
    /**
     * Закрепляет или открепляет сообщение.
     *
     * @param messageId — Идентификатор сообщения.
     * @param pinned — Требуемое состояние закрепления сообщения.
     */
    mutationFn: ({
      messageId,
      pinned,
    }: {
      messageId: string;
      pinned: boolean;
    }) => api.setPersonalChatPin(scopeId, messageId, pinned),
    /**
     * Обновляет список закреплений после изменения.
     *
     * @param _ — Неиспользуемый результат операции.
     * @param pinned — Требуемое состояние закрепления сообщения.
     */
    onSuccess: (_, { pinned }) => {
      setAnnouncement(
        pinned
          ? "Сообщение закреплено для участников чата."
          : "Сообщение откреплено.",
      );
      void client.invalidateQueries({ queryKey });
      void client.invalidateQueries({
        queryKey: ["personal-chat", scopeId, user?.id],
      });
    },
    /** Показывает ошибку изменения закрепления. */
    onError: () => {
      void client.invalidateQueries({ queryKey });
    },
  });
  return {
    items: enabled && !query.isError ? query.data?.items || [] : [],
    query,
    mutation,
    announcement,
  };
}

/**
 * Для закрепления сообщений используется та же навигация по контексту, что и для поиска, включая более раннюю историю.
 *
 * @param items — Закреплённые сообщения чата.
 * @param onSelect — Обработчик выбора элемента.
 * @param onUnpin — Обработчик снятия закрепления.
 * @param busy — Признак выполняющейся операции.
 * @param error — Ошибка операции.
 * @param loading — Выполняется ли загрузка.
 */
export function PersonalChatPins({
  items,
  onSelect,
  onUnpin,
  busy,
  error,
  loading,
}: {
  items: ChatMessage[];
  onSelect: (id: string) => void;
  onUnpin?: (id: string) => void;
  busy: boolean;
  error: unknown;
  loading: boolean;
}) {
  const [open, setOpen] = useState(false);
  const trigger = useRef<HTMLButtonElement>(null);
  const first = items[0];
  /**
   * Формирует краткий текст закреплённого сообщения.
   *
   * @param message — Сообщение чата.
   */
  const preview = (message: ChatMessage) =>
    message.text || message.attachments[0]?.filename || "Вложение";
  /**
   * Переходит к выбранному закреплённому сообщению.
   *
   * @param id — Идентификатор закреплённого сообщения.
   */
  const select = (id: string) => {
    setOpen(false);
    onSelect(id);
  };
  return (
    <>
      {first && (
        <div className="chat-pinned-bar" aria-label="Закреплённые сообщения">
          <button
            type="button"
            className="chat-pinned-jump"
            onClick={() => select(first.id)}
          >
            <Pin size={20} aria-hidden="true" />
            <span className="chat-pinned-copy">
              <strong>Закреплённое сообщение</strong>
              <span>
                {first.senderName}: {preview(first)}
              </span>
            </span>
          </button>
          <button
            ref={trigger}
            type="button"
            className="chat-pinned-count"
            aria-label={`Все закреплённые сообщения (${items.length})`}
            aria-haspopup="dialog"
            onClick={() => setOpen(true)}
          >
            {items.length}
            <ChevronRight size={16} aria-hidden="true" />
          </button>
        </div>
      )}
      {open && (
        <Modal
          title="Закреплённые сообщения"
          onClose={() => setOpen(false)}
          returnFocus={() => trigger.current}
        >
          <p className="field-hint">
            Важное под рукой у всех участников чата. Можно закрепить до 20
            сообщений.
          </p>
          <ErrorNotice error={error} />
          {!items.length && !error && (
            <p className="field-hint" role="status">
              {loading
                ? "Загружаем закреплённые сообщения…"
                : "Закреплённых сообщений пока нет."}
            </p>
          )}
          <div className="chat-pinned-list">
            {items.map((message) => (
              <div className="chat-pinned-item" key={message.id}>
                <button
                  type="button"
                  className="chat-pinned-jump"
                  onClick={() => select(message.id)}
                >
                  <Pin size={18} aria-hidden="true" />
                  <span className="chat-pinned-copy">
                    <strong>{message.senderName}</strong>
                    <span>{preview(message)}</span>
                    <small>{formatDate(message.createdAt)}</small>
                  </span>
                </button>
                {onUnpin && (
                  <button
                    type="button"
                    className="icon-button"
                    disabled={busy}
                    title="Открепить сообщение"
                    aria-label={`Открепить сообщение от ${message.senderName}`}
                    onClick={(event) => {
                      // Строка может исчезнуть; удерживайте фокус клавиатуры внутри диалогового
                      // окна.
                      event.currentTarget
                        .closest('[role="dialog"]')
                        ?.querySelector<HTMLButtonElement>("button")
                        ?.focus();
                      onUnpin(message.id);
                    }}
                  >
                    <PinOff size={18} aria-hidden="true" />
                  </button>
                )}
              </div>
            ))}
          </div>
        </Modal>
      )}
    </>
  );
}
