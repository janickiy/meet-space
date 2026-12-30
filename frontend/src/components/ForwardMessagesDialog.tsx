import { useEffect, useId, useRef, useState } from "react";
import {
  useInfiniteQuery,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import {
  Check,
  Forward,
  MessageCircle,
  Paperclip,
  Search,
  UserRound,
  X,
} from "lucide-react";
import { api } from "../api";
import { useAuth } from "../auth";
import type { ChatMessage, PersonalConversation, PersonalPeer } from "../types";
import { ConversationAvatar } from "./GroupChats";
import { UserAvatar } from "./UserAvatar";
import { Button, ErrorNotice, Modal } from "./ui";
import "./forward-messages-dialog.css";

interface ForwardMessagesDialogProps {
  sourceType: "conversation" | "conference";
  sourceId: string;
  messages: ChatMessage[];
  onClose: () => void;
  onForwarded: (target: PersonalConversation, count: number) => void;
}

type Recipient =
  | { kind: "conversation"; item: PersonalConversation }
  | { kind: "user"; item: PersonalPeer };

/**
 * Строит устойчивый ключ получателя с учётом его типа.
 *
 * @param recipient — Получатель пересылаемых сообщений.
 */
function recipientKey(recipient: Recipient) {
  return `${recipient.kind}:${recipient.item.id}`;
}

/**
 * Определяет отображаемое имя адресата.
 *
 * @param recipient — Получатель пересылаемых сообщений.
 */
function recipientName(recipient: Recipient) {
  if (recipient.kind === "user") return recipient.item.displayName;
  return recipient.item.type === "group"
    ? recipient.item.name
    : recipient.item.peer.displayName;
}

/**
 * Выбирает аватар для адресата пересылки.
 *
 * @param recipient — Получатель пересылаемых сообщений.
 */
function RecipientAvatar({ recipient }: { recipient: Recipient }) {
  return recipient.kind === "conversation" ? (
    <ConversationAvatar conversation={recipient.item} />
  ) : (
    <UserAvatar id={recipient.item.id} name={recipient.item.displayName} />
  );
}

/**
 * Изолирует выбор адресата пересылки при смене аккаунта или чата.
 *
 * @param props — Исходная переписка, выбранные сообщения и обработчики пересылки.
 */
export function ForwardMessagesDialog(props: ForwardMessagesDialogProps) {
  const { user } = useAuth();
  if (!user || user.guestConferenceId) return null;
  return (
    <ForwardMessagesForm
      key={`${user.id}:${props.sourceType}:${props.sourceId}:${props.messages.map((message) => message.id).join(",")}`}
      {...props}
      actorId={user.id}
    />
  );
}

/**
 * Управляет поиском получателя и подтверждением пересылки.
 *
 * @param sourceType — Тип исходной переписки.
 * @param sourceId — Идентификатор исходного чата.
 * @param messages — Сообщения выбранной переписки.
 * @param onClose — Обработчик закрытия.
 * @param onForwarded — Уведомление об успешной пересылке.
 * @param actorId — Идентификатор инициатора операции.
 */
function ForwardMessagesForm({
  sourceType,
  sourceId,
  messages,
  onClose,
  onForwarded,
  actorId,
}: ForwardMessagesDialogProps & { actorId: string }) {
  const client = useQueryClient();
  const searchId = useId();
  const radioName = useId();
  const [text, setText] = useState("");
  const [search, setSearch] = useState("");
  const [selected, setSelected] = useState<Recipient | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const controller = useRef<AbortController | null>(null);
  const requestId = useRef<string | null>(null);
  const retries = useRef(
    new Map<
      string,
      {
        clientRequestId: string;
        conversation?: PersonalConversation;
      }
    >(),
  );
  const messageIds = [...new Set(messages.map((message) => message.id))];
  const attachments = messages.flatMap((message) => message.attachments);
  const attachmentBytes = attachments.reduce(
    (sum, attachment) => sum + attachment.size,
    0,
  );
  const validation =
    !messageIds.length || messageIds.length > 30
      ? "Выберите от 1 до 30 сообщений для пересылки."
      : messages.some((message) => message.deletedAt || message.call)
        ? "Удалённые сообщения и историю звонков переслать нельзя."
        : attachments.length > 20
          ? "За один раз можно переслать не более 20 вложений. Выберите меньше сообщений."
          : attachmentBytes > 100 * 1024 * 1024
            ? "Общий размер вложений превышает 100 МБ. Выберите меньше сообщений и перешлите их отдельно."
            : "";
  const invalid = !!validation;

  useEffect(() => {
    const timer = setTimeout(() => setSearch(text.trim()), 300);
    return () => clearTimeout(timer);
  }, [text]);
  useEffect(
    () => () => {
      controller.current?.abort();
      controller.current = null;
    },
    [],
  );

  const conversations = useInfiniteQuery({
    queryKey: ["forward-conversations", actorId, search],
    initialPageParam: undefined as string | undefined,
    /**
     * Загружает страницу доступных переписок.
     *
     * @param pageParam — Курсор запрашиваемой страницы.
     * @param signal — Сигнал отмены операции.
     */
    queryFn: ({ pageParam, signal }) =>
      api.personalConversations(pageParam, signal, 20, { search }),
    /**
     * Возвращает курсор продолжения списка диалогов.
     *
     * @param last — Последняя полученная страница.
     */
    getNextPageParam: (last) => last.nextCursor || undefined,
    retry: false,
  });
  const users = useQuery({
    queryKey: ["forward-users", actorId, search],
    /**
     * Ищет адресатов среди пользователей.
     *
     * @param signal — Сигнал отмены операции.
     */
    queryFn: ({ signal }) => api.searchPersonalUsers(search, signal),
    enabled: Array.from(search).length >= 2,
    retry: false,
  });
  const chats = [
    ...new Map(
      (conversations.data?.pages.flatMap((page) => page.items) || []).map(
        (conversation) => [conversation.id, conversation] as const,
      ),
    ).values(),
  ];
  const knownPeers = new Set(
    chats.flatMap((chat) => (chat.type === "direct" ? [chat.peer.id] : [])),
  );
  const people = (users.data?.items || []).filter(
    (person) => person.id !== actorId && !knownPeers.has(person.id),
  );
  const currentSearch = text.trim() === search;
  const searchingPeople = Array.from(search).length >= 2;
  const loading =
    !currentSearch ||
    conversations.isPending ||
    (searchingPeople && users.isPending);

  /**
   * Выбирает адресата пересылки.
   *
   * @param recipient — Получатель пересылаемых сообщений.
   */
  function choose(recipient: Recipient) {
    if (controller.current) return;
    setSelected(recipient);
    setError(null);
  }

  /** Передаёт сообщения выбранному адресату. */
  async function send() {
    if (!selected || invalid || controller.current) return;
    const recipient = selected;
    const operation = new AbortController();
    controller.current = operation;
    setBusy(true);
    setError(null);
    const key = recipientKey(recipient);
    let retry = retries.current.get(key);
    if (!retry) {
      requestId.current ||= crypto.randomUUID();
      retry = { clientRequestId: requestId.current };
      retries.current.set(key, retry);
    }
    try {
      const conversation =
        recipient.kind === "conversation"
          ? recipient.item
          : retry.conversation ||
            (await api.createPersonalConversation(recipient.item.id)).item;
      if (operation.signal.aborted) return;
      retry.conversation = conversation;
      const result = await api.forwardMessages(
        conversation.id,
        {
          sourceType,
          sourceId,
          messageIds,
          clientRequestId: retry.clientRequestId,
        },
        operation.signal,
      );
      if (operation.signal.aborted) return;
      void client.invalidateQueries({
        queryKey: ["personal-chat", conversation.id, actorId],
      });
      void client.invalidateQueries({ queryKey: ["personal-list", actorId] });
      void client.invalidateQueries({
        queryKey: ["personal-summary", actorId],
      });
      onForwarded(conversation, result.items.length);
      onClose();
    } catch (caught) {
      if (!operation.signal.aborted) setError(caught);
    } finally {
      if (!operation.signal.aborted && controller.current === operation) {
        controller.current = null;
        setBusy(false);
      }
    }
  }

  /**
   * Выводит строку выбора адресата.
   *
   * @param recipient — Получатель пересылаемых сообщений.
   */
  function recipientRow(recipient: Recipient) {
    const checked =
      !!selected && recipientKey(selected) === recipientKey(recipient);
    const label = recipientName(recipient);
    const subtitle =
      recipient.kind === "user"
        ? "Пользователь"
        : recipient.item.type === "group"
          ? `Группа · ${recipient.item.memberCount} участн.`
          : "Личный чат";
    return (
      <label
        className={`forward-recipient${checked ? " is-selected" : ""}`}
        key={recipientKey(recipient)}
      >
        <RecipientAvatar recipient={recipient} />
        <span className="forward-recipient-copy">
          <strong>{label}</strong>
          <small>{subtitle}</small>
        </span>
        <input
          type="radio"
          name={radioName}
          checked={checked}
          disabled={busy}
          aria-label={`${label}, ${subtitle}`}
          onChange={() => choose(recipient)}
        />
        <span className="forward-recipient-check" aria-hidden="true">
          <Check size={14} />
        </span>
      </label>
    );
  }

  return (
    <Modal
      title="Переслать сообщения"
      className="forward-messages-dialog"
      onClose={() => {
        if (!controller.current) onClose();
      }}
    >
      <details className="forward-preview" open={messages.length === 1}>
        <summary>
          <Forward size={17} aria-hidden="true" />
          Сообщения: {messageIds.length}
        </summary>
        <ol className="forward-preview-list">
          {messages.map((message) => (
            <li key={message.id}>
              <strong>
                {message.forwardedFrom?.senderName || message.senderName}
              </strong>
              {message.text && <p>{message.text}</p>}
              {message.attachments.map((file) => (
                <span className="forward-preview-file" key={file.id}>
                  <Paperclip size={14} aria-hidden="true" />
                  {file.filename}
                </span>
              ))}
            </li>
          ))}
        </ol>
      </details>
      <ErrorNotice>{validation || null}</ErrorNotice>
      <label className="forward-search" htmlFor={searchId}>
        <Search size={18} aria-hidden="true" />
        <span className="sr-only">Найти чат или пользователя</span>
        <input
          data-autofocus
          id={searchId}
          type="search"
          placeholder="Найти чат или пользователя"
          autoComplete="off"
          maxLength={100}
          value={text}
          disabled={busy}
          onChange={(event) => setText(event.target.value)}
        />
      </label>
      <p className="forward-search-hint">
        Выберите чат или найдите пользователя по имени: минимум 2 символа.
      </p>
      <div
        className="forward-recipient-list"
        role="radiogroup"
        aria-label="Получатели"
        aria-busy={loading}
      >
        {loading && (
          <p className="forward-empty" role="status">
            Ищем получателей…
          </p>
        )}
        {currentSearch && (
          <>
            {!!chats.length && (
              <h3>
                <MessageCircle size={15} aria-hidden="true" />
                Чаты
              </h3>
            )}
            {chats.map((item) => recipientRow({ kind: "conversation", item }))}
            <ErrorNotice error={conversations.error} />
            {conversations.isError && (
              <Button
                variant="outline"
                disabled={busy}
                onClick={() => void conversations.refetch()}
              >
                Повторить загрузку чатов
              </Button>
            )}
            {conversations.hasNextPage && (
              <Button
                variant="outline"
                disabled={busy}
                busy={conversations.isFetchingNextPage}
                onClick={() => void conversations.fetchNextPage()}
              >
                Ещё чаты
              </Button>
            )}
            {!!people.length && (
              <h3>
                <UserRound size={15} aria-hidden="true" />
                Пользователи
              </h3>
            )}
            {people.map((item) => recipientRow({ kind: "user", item }))}
            {searchingPeople && <ErrorNotice error={users.error} />}
            {searchingPeople && users.isError && (
              <Button
                variant="outline"
                disabled={busy}
                onClick={() => void users.refetch()}
              >
                Повторить поиск пользователей
              </Button>
            )}
            {!loading &&
              !conversations.isError &&
              !users.isError &&
              !chats.length &&
              !people.length && (
                <p className="forward-empty">
                  {search
                    ? "Получатели не найдены. Попробуйте другое имя."
                    : "Чатов пока нет. Найдите пользователя по имени."}
                </p>
              )}
          </>
        )}
      </div>
      {selected && (
        <div className="forward-selected" role="status">
          <RecipientAvatar recipient={selected} />
          <span>
            <small>Получатель</small>
            <strong>{recipientName(selected)}</strong>
          </span>
          <button
            className="icon-button"
            type="button"
            aria-label="Снять выбор получателя"
            disabled={busy}
            onClick={() => {
              setSelected(null);
              setError(null);
            }}
          >
            <X size={18} />
          </button>
        </div>
      )}
      <ErrorNotice error={error} />
      <div className="forward-dialog-actions">
        <Button variant="outline" disabled={busy} onClick={onClose}>
          Отмена
        </Button>
        <Button
          disabled={!selected || invalid}
          busy={busy}
          onClick={() => void send()}
        >
          <Forward size={18} />
          {error ? "Повторить пересылку" : "Переслать"}
        </Button>
      </div>
    </Modal>
  );
}
