import {
  lazy,
  Suspense,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import {
  Link,
  NavLink,
  useLocation,
  useParams,
  useSearchParams,
  useNavigate,
} from "react-router";
import {
  useInfiniteQuery,
  useQuery,
  useQueryClient,
  skipToken,
} from "@tanstack/react-query";
import {
  ArrowLeft,
  BellOff,
  MessageCircle,
  MessagesSquare,
  Search,
  RefreshCw,
  SquarePen,
  Users,
  X,
} from "lucide-react";
import { api, ApiError, personalChatAPI, chatIsProtected } from "../api";
import { useAuth } from "../auth";
import { chatTime } from "../chatPresentation";
import { ConversationActions } from "../components/FolderPicker";
import { PersonalInfoScreen } from "../components/PersonalInfoScreen";
import { personalInfoLink } from "../navigation";
import { DirectCallButton } from "../components/DirectCallButton";
import { PersonalPeerStatus } from "../components/PersonalPeerStatus";
import { PersonalPeerPresenceProvider } from "../usePersonalPeerPresence";
import { MessageThread } from "../components/ChatPanel";
import { PersonalChatSearchModal } from "../components/PersonalChatSearch";
import { ItemActions } from "../components/ItemActions";
import { NewDirectChatModal } from "../components/NewDirectChatModal";
import { UnreadMessageCount } from "../components/UnreadMessageCount";
import { Button, ErrorNotice, Modal } from "../components/ui";
import { MessagingSkeleton } from "../components/MessagingSkeleton";
import { ConversationAvatar, GroupCreateModal } from "../components/GroupChats";
import type { ConversationFilters, PersonalConversation } from "../types";
import { revokePersonalConversation } from "../personalRealtime";
import { useTypingPublisher } from "../personalTyping";
import "./personal.css";

const EncryptionPanel = lazy(() => import("../e2ee/EncryptionPanel"));
/** Управляет списком переписок и открытым чатом. */
export function PersonalPage() {
  const { id } = useParams();
  const location = useLocation();
  const client = useQueryClient();
  const navigate = useNavigate();
  const [params, setParams] = useSearchParams();
  const filter = ["direct", "group", "unread"].includes(
    params.get("filter") || "",
  )
    ? params.get("filter")!
    : "all";
  const [creating, setCreating] = useState(false);
  const [newDirect, setNewDirect] = useState(false);
  const infoOpen = params.get("view") === "info";
  const profileId = params.get("profile") || undefined;
  /** Открывает сведения о текущей переписке. */
  const openInfo = () => navigate(personalInfoLink(id!, location.search, true));
  /** Возвращает от сведений к сообщениям. */
  const closeInfo = () => {
    navigate(personalInfoLink(id!, location.search));
    requestAnimationFrame(() =>
      (userInfoTrigger.current || infoTrigger.current)?.focus(),
    );
  };
  const [messageSearchOpen, setMessageSearchOpen] = useState(false);
  const [messageFocus, setMessageFocus] = useState<{
    id: string;
    request: number;
  }>();
  const messageSearchTrigger = useRef<HTMLButtonElement>(null);
  const [keyboardOpen, setKeyboardOpen] = useState(false);
  const infoTrigger = useRef<HTMLButtonElement>(null);
  const userInfoTrigger = useRef<HTMLButtonElement>(null);
  const root = useRef<HTMLElement>(null);
  useEffect(() => {
    const viewport = window.visualViewport;
    /** Измеряет доступное место для элементов переписки. */
    const measure = () => {
      const element = root.current;
      if (!element || !window.matchMedia("(max-width:767px)").matches) return;
      const visibleHeight =
        (viewport?.height ?? window.innerHeight) + (viewport?.offsetTop ?? 0);
      const keyboard = visibleHeight < window.innerHeight - 100;
      setKeyboardOpen(keyboard);
      const footerHeight =
        document.querySelector(".workspace-footer")?.getBoundingClientRect()
          .height ?? 0;
      const bottom = id
        ? 0
        : keyboard
          ? 12
          : Math.max(
              footerHeight,
              (document
                .querySelector(".mobile-bottom-nav")
                ?.getBoundingClientRect().height ?? 64) + 20,
            );
      // Прокрутка страницы не должна увеличивать переписку и снова выталкивать футер за экран.
      const documentTop = element.getBoundingClientRect().top + window.scrollY;
      element.style.setProperty(
        "--personal-mobile-height",
        `${Math.max(180, visibleHeight - documentTop - bottom)}px`,
      );
    };
    measure();
    viewport?.addEventListener("resize", measure);
    viewport?.addEventListener("scroll", measure);
    window.addEventListener("resize", measure);
    const footer = document.querySelector(".workspace-footer");
    const footerResize =
      typeof ResizeObserver === "undefined"
        ? undefined
        : new ResizeObserver(measure);
    if (footer) footerResize?.observe(footer);
    return () => {
      viewport?.removeEventListener("resize", measure);
      viewport?.removeEventListener("scroll", measure);
      window.removeEventListener("resize", measure);
      footerResize?.disconnect();
    };
  }, [id]);
  const { user } = useAuth();
  const [encryptionOpen, setEncryptionOpen] = useState(false);
  const deviceState = useQuery<string>({
    queryKey: ["e2ee-state", user?.id],
    queryFn: skipToken,
    enabled: false,
    staleTime: Infinity,
  }).data;
  const connection = useQuery<string>({
    queryKey: ["personal-connection", user?.id],
    queryFn: skipToken,
    enabled: false,
    staleTime: Infinity,
  });
  const threadVersion = useQuery({
    queryKey: ["personal-thread-version", id, user?.id],
    /** Задаёт начальное нулевое значение счётчика. */
    queryFn: () => 0,
    initialData: 0,
    staleTime: Infinity,
    enabled: false,
  });
  /** Очищает недоступную переписку для текущего пользователя. */
  const revoke = useCallback(() => {
    if (!id || !user) return;
    revokePersonalConversation(client, id, user.id);
    setMessageSearchOpen(false);
    setMessageFocus(undefined);
    navigate(personalInfoLink("", location.search), { replace: true });
  }, [client, id, user, navigate, location.search]);
  const paramSearch = params.get("search") || "";
  const [search, setSearch] = useState(paramSearch);
  useEffect(() => setSearch(paramSearch), [paramSearch]);
  useEffect(() => {
    const timer = setTimeout(() => {
      const next = new URLSearchParams(params);
      if (search.trim()) next.set("search", search.trim());
      else next.delete("search");
      if (next.toString() !== params.toString())
        setParams(next, { replace: true });
    }, 300);
    return () => clearTimeout(timer);
  }, [search, params, setParams]);
  const filters = useMemo<ConversationFilters>(
    () => ({
      ...(filter === "direct" || filter === "group" ? { type: filter } : {}),
      ...(filter === "unread" ? { unreadOnly: true } : {}),
      ...(params.get("search") ? { search: params.get("search")! } : {}),
    }),
    [filter, params],
  );
  const list = useInfiniteQuery({
    queryKey: ["personal-list", user?.id, filters],
    initialPageParam: undefined as string | undefined,
    /**
     * Загружает часть списка переписок.
     *
     * @param pageParam — Курсор запрашиваемой страницы.
     * @param signal — Сигнал отмены операции.
     */
    queryFn: ({ pageParam, signal }) =>
      api.personalConversations(pageParam, signal, 50, filters),
    /**
     * Возвращает курсор для подгрузки диалогов.
     *
     * @param p — Полученная страница диалогов.
     */
    getNextPageParam: (p) => p.nextCursor || undefined,
    refetchInterval: 30000,
  });
  const detail = useQuery({
    queryKey: ["personal-detail", id, user?.id],
    /**
     * Проверяет доступ к выбранной переписке.
     *
     * @param signal — Сигнал отмены операции.
     */
    queryFn: ({ signal }) => api.personalConversation(id!, signal),
    enabled: !!id,
    /**
     * Выбирает частоту обновления переписки.
     *
     * @param query — Состояние запроса в кэше.
     */
    refetchInterval: (query) =>
      query.state.data?.item.type === "group" ||
      !query.state.data?.item.e2eeEnabled
        ? 15000
        : false,
    /**
     * Определяет допустимость повтора запроса переписки.
     *
     * @param failures — Число неудачных попыток запроса.
     * @param error — Ошибка операции.
     */
    retry: (failures, error) =>
      !(error instanceof ApiError && [403, 404].includes(error.status)) &&
      failures < 3,
  });
  const conversations = Array.from(
    new Map(
      (list.data?.pages.flatMap((p) => p.items) || []).map((c) => [c.id, c]),
    ).values(),
  ).sort(
    (left, right) =>
      Date.parse(right.lastMessageAt || right.createdAt) -
      Date.parse(left.lastMessageAt || left.createdAt),
  );
  const inaccessible =
    detail.error instanceof ApiError &&
    [403, 404].includes(detail.error.status);
  const selected = inaccessible ? undefined : detail.data?.item;
  const encrypted =
    !!selected && chatIsProtected(selected.id, selected.e2eeEnabled);
  const waitingForDevices = useQuery({
    queryKey: ["e2ee-waiting", user?.id, id],
    enabled: encrypted && !!id && deviceState === "connected",
    /**
     * Проверяет готовность устройств к защищённой переписке.
     *
     * @param signal — Сигнал отмены операции.
     */
    queryFn: async ({ signal }) => {
      const { directory } = await import("../e2ee/devices");
      const roster = await directory(id!, signal);
      return roster.members.some((m) => !m.devices?.length);
    },
    /**
     * Определяет частоту проверки реестра устройств.
     *
     * @param query — Состояние запроса в кэше.
     */
    refetchInterval: (query) => (query.state.data ? 30_000 : false),
    staleTime: 30_000,
    retry: false,
  });
  const reminder = useQuery({
    queryKey: ["e2ee-reminder", user?.id],
    enabled: !!user?.id && encrypted && deviceState === "connected",
    /** Проверяет необходимость напомнить о восстановлении. */
    queryFn: async () =>
      (await import("../e2ee/devices")).recoveryReminder(user!.id),
    retry: false,
  });
  const needsDevice = encrypted && deviceState !== "connected";
  const threadVisible = !messageSearchOpen && !infoOpen && !encryptionOpen;
  const onTyping = useTypingPublisher(
    selected?.type === "direct" && user && threadVisible && !needsDevice
      ? selected.id
      : undefined,
  );
  const cutoff =
    selected?.type === "direct" ? selected.historyClearedThrough : undefined;
  useEffect(() => {
    if (user?.id && id && encrypted && cutoff)
      void import("../e2ee/vault")
        .then(({ clearHistoryThrough }) =>
          clearHistoryThrough(user.id, id, cutoff),
        )
        .catch(() => {});
  }, [encrypted, id, user?.id, cutoff]);
  useEffect(() => setEncryptionOpen(false), [id, user?.id]);
  useEffect(() => {
    if (inaccessible && detail.data?.item.type === "group") revoke();
  }, [inaccessible, detail.data, revoke]);
  useEffect(() => {
    setMessageSearchOpen(false);
    setMessageFocus(undefined);
  }, [
    id,
    selected?.type === "direct" ? selected.historyClearedThrough : 0,
    threadVersion.data,
  ]);
  return (
    <PersonalPeerPresenceProvider
      conversation={selected?.type === "direct" ? selected : undefined}
    >
      <section
        className={`personal-page ${id ? "personal-selected" : ""}`}
        data-keyboard-open={keyboardOpen || undefined}
        ref={root}
        aria-label="Чаты"
      >
        <aside className="personal-sidebar">
          <div className="section-heading">
            <h1>Чаты</h1>
            <ItemActions
              label="Новый чат"
              triggerIcon={<SquarePen size={20} aria-hidden="true" />}
              actions={[
                {
                  label: "Личный чат",
                  icon: <MessageCircle size={18} />,
                  /** Открывает создание личного диалога. */
                  run: () => setNewDirect(true),
                },
                {
                  label: "Создать группу",
                  icon: <Users size={18} />,
                  /** Открывает форму новой группы. */
                  run: () => setCreating(true),
                },
              ]}
            />
          </div>
          <label className="personal-search">
            <Search size={18} />
            <input
              type="search"
              aria-label="Поиск переписок"
              value={search}
              placeholder="Найти переписку"
              onChange={(e) => setSearch(e.target.value)}
            />
          </label>
          <div
            className="personal-filters"
            role="group"
            aria-label="Фильтр переписок"
          >
            {(
              [
                ["all", "Все"],
                ["direct", "Личные"],
                ["group", "Группы"],
                ["unread", "Новые"],
              ] as const
            ).map(([value, label]) => (
              <button
                type="button"
                key={value}
                aria-pressed={filter === value}
                onClick={() => {
                  const next = new URLSearchParams(params);
                  if (value === "all") next.delete("filter");
                  else next.set("filter", value);
                  setParams(next);
                }}
              >
                {label}
              </button>
            ))}
          </div>
          <ErrorNotice error={list.error} />
          {list.isError && (
            <Button variant="outline" onClick={() => void list.refetch()}>
              Повторить загрузку
            </Button>
          )}
          {list.isPending && <MessagingSkeleton rows={4} />}
          <nav className="personal-conversations" aria-label="Переписки">
            {conversations.map((c) => (
              <NavLink
                key={c.id}
                to={personalInfoLink(c.id, location.search)}
                className={({ isActive }) =>
                  `personal-conversation ${isActive ? "selected" : ""}`
                }
              >
                <ConversationAvatar conversation={c} />
                <span className="personal-preview">
                  <strong>{conversationName(c)}</strong>
                  <span>
                    {c.type === "group" && c.preview && c.lastSender
                      ? `${c.lastSender.id === user?.id ? "Вы" : c.lastSender.displayName}: `
                      : ""}
                    {c.preview || "Начните переписку"}
                  </span>
                </span>
                <span className="personal-meta">
                  <time>
                    {c.lastMessageAt ? chatTime(c.lastMessageAt) : ""}
                  </time>
                  <UnreadMessageCount count={c.unreadCount} />
                  {c.notificationsEnabled === false && (
                    <BellOff size={14} aria-label="Уведомления отключены" />
                  )}
                </span>
              </NavLink>
            ))}
            {!list.isPending && !list.isError && !conversations.length && (
              <div className="messaging-empty">
                <MessageCircle aria-hidden="true" />
                <h3 className={!search ? "personal-empty-title" : undefined}>
                  {search
                    ? "Переписки не найдены"
                    : filter === "group"
                      ? "Пока нет групп. Создайте группу для общения с командой."
                      : filter === "unread"
                        ? "Непрочитанных сообщений нет."
                        : "Пока нет переписок"}
                </h3>
                {!search && filter === "all" && (
                  <>
                    <p>Начните разговор с коллегой или создайте группу.</p>
                    <Button onClick={() => setNewDirect(true)}>
                      Новый чат
                    </Button>
                  </>
                )}
              </div>
            )}
          </nav>
          {list.hasNextPage && (
            <Button
              variant="outline"
              busy={list.isFetchingNextPage}
              onClick={() => void list.fetchNextPage()}
            >
              Ещё переписки
            </Button>
          )}
        </aside>
        <div className="personal-content">
          {!id ? (
            <div className="personal-placeholder">
              <MessagesSquare size={40} />
              <h2>Разговор начинается здесь</h2>
              <p>
                Выберите переписку или начните новую.
                <br />
                Команда всегда рядом.
              </p>
              <Button onClick={() => setNewDirect(true)}>
                <SquarePen size={18} />
                Новый чат
              </Button>
              <small>Личные разговоры и группы в одном месте</small>
            </div>
          ) : (
            <>
              <div
                className="personal-chat-view"
                hidden={infoOpen && !!selected}
              >
                <header className="personal-header">
                  <Link
                    className="personal-back"
                    to={personalInfoLink("", location.search)}
                    aria-label="Назад к перепискам"
                  >
                    <ArrowLeft />
                  </Link>
                  {selected?.type === "direct" ? (
                    <button
                      ref={userInfoTrigger}
                      type="button"
                      className="personal-peer-button"
                      aria-label={`Информация о пользователе: ${selected.peer.displayName}`}
                      onClick={openInfo}
                    >
                      <ConversationAvatar conversation={selected} />
                      <span className="personal-header-copy">
                        <strong>{selected.peer.displayName}</strong>
                        <PersonalPeerStatus
                          conversation={selected}
                          showTyping
                          onAccessDenied={revoke}
                        />
                      </span>
                    </button>
                  ) : (
                    <button
                      ref={infoTrigger}
                      type="button"
                      className="personal-peer-button"
                      aria-label="Информация о группе"
                      disabled={!selected}
                      onClick={openInfo}
                    >
                      {selected && (
                        <ConversationAvatar conversation={selected} />
                      )}
                      <span className="personal-header-copy">
                        <strong>
                          {selected ? conversationName(selected) : "Переписка"}
                        </strong>
                        {selected?.type === "group" && (
                          <small>{selected.memberCount} участн.</small>
                        )}
                      </span>
                    </button>
                  )}
                  {selected?.type === "direct" && (
                    <DirectCallButton
                      userId={selected.peer.id}
                      name={selected.peer.displayName}
                    />
                  )}
                  {selected && (
                    <button
                      ref={messageSearchTrigger}
                      type="button"
                      className="icon-button"
                      aria-label="Найти в чате"
                      title="Найти в чате"
                      onClick={() => setMessageSearchOpen(true)}
                    >
                      <Search size={20} aria-hidden="true" />
                    </button>
                  )}
                  {selected && (
                    <ConversationActions
                      conversation={selected}
                      onGroupInfo={openInfo}
                    />
                  )}
                </header>
                {connection.data === "reconnecting" && (
                  <div className="personal-reconnect" role="status">
                    <RefreshCw size={16} aria-hidden="true" />
                    Переподключаемся… Сообщения обновятся автоматически.
                  </div>
                )}
                {encrypted && (needsDevice || waitingForDevices.data) && (
                  <div className="personal-reconnect" role="status">
                    {!deviceState
                      ? "Подключаем шифрование…"
                      : deviceState === "error"
                        ? "Не удалось подключить шифрование."
                        : needsDevice
                          ? "Подтвердите этот браузер для доступа к чату."
                          : "Ждём, пока все участники подключат устройства."}
                    {!!deviceState && (
                      <Button
                        variant="outline"
                        onClick={() => setEncryptionOpen(true)}
                      >
                        {needsDevice ? "Подключить" : "Подробнее"}
                      </Button>
                    )}
                  </div>
                )}
                {encrypted &&
                  !needsDevice &&
                  !waitingForDevices.data &&
                  reminder.data &&
                  user && (
                    <div
                      className="personal-reconnect personal-recovery"
                      role="status"
                    >
                      <span>
                        Чтобы не потерять доступ при смене браузера, настройте
                        восстановление.
                      </span>
                      <Button
                        variant="outline"
                        onClick={() => setEncryptionOpen(true)}
                      >
                        Настроить
                      </Button>
                      <button
                        className="icon-button"
                        aria-label="Скрыть напоминание о восстановлении"
                        onClick={() => {
                          client.setQueryData(
                            ["e2ee-reminder", user.id],
                            false,
                          );
                          void import("../e2ee/devices")
                            .then(({ dismissRecoveryReminder }) =>
                              dismissRecoveryReminder(user.id),
                            )
                            .catch(() => {});
                        }}
                      >
                        <X size={16} />
                      </button>
                    </div>
                  )}
                <ErrorNotice error={detail.error} />
                {detail.isPending ? (
                  <MessagingSkeleton rows={4} />
                ) : (
                  selected && (
                    <MessageThread
                      key={`${id}:${selected.type === "direct" ? selected.historyClearedThrough || 0 : 0}:${threadVersion.data}`}
                      scopeId={id}
                      transport={personalChatAPI}
                      personal
                      encrypted={encrypted}
                      readOnly={needsDevice}
                      readOnlyReason="Для отправки сообщений нужен подключённый браузер."
                      visible={threadVisible}
                      onTyping={onTyping}
                      focusMessageId={messageFocus?.id}
                      focusRequest={messageFocus?.request}
                      onLatest={() => setMessageFocus(undefined)}
                      onFocusMessage={(messageId) =>
                        setMessageFocus((old) => ({
                          id: messageId,
                          request: (old?.request || 0) + 1,
                        }))
                      }
                      composerPlaceholder={
                        selected.type === "group"
                          ? "Напишите в группу…"
                          : "Напишите сообщение…"
                      }
                      requireAuthenticatedDownloads={selected.type === "group"}
                      onAccessDenied={
                        selected.type === "group" ? revoke : undefined
                      }
                    />
                  )
                )}
              </div>
              {infoOpen && selected && (
                <PersonalInfoScreen
                  key={`${user?.id}:${id}:${profileId || ""}:${threadVersion.data}`}
                  conversation={selected}
                  profileId={selected.type === "group" ? profileId : undefined}
                  onBack={() => {
                    if (selected.type === "group" && profileId) openInfo();
                    else closeInfo();
                  }}
                  onChat={closeInfo}
                  onEncryption={() => setEncryptionOpen(true)}
                  onProfile={(personId) =>
                    navigate(
                      personalInfoLink(id!, location.search, true, personId),
                    )
                  }
                  onMessage={(messageId) => {
                    setMessageFocus((old) => ({
                      id: messageId,
                      request: (old?.request || 0) + 1,
                    }));
                    closeInfo();
                  }}
                  onAccessDenied={revoke}
                />
              )}
            </>
          )}
        </div>
        {encryptionOpen && selected && user && (
          <Modal
            title="Сквозное шифрование"
            onClose={() => setEncryptionOpen(false)}
          >
            <Suspense fallback={<p role="status">Загрузка…</p>}>
              <EncryptionPanel
                key={user.id + selected.id}
                userId={user.id}
                conversation={selected}
              />
            </Suspense>
          </Modal>
        )}
        {messageSearchOpen && selected && id && (
          <PersonalChatSearchModal
            key={`${user?.id}:${id}:${threadVersion.data}:${selected.type === "direct" ? selected.historyClearedThrough || 0 : 0}`}
            conversationId={id}
            conversationName={conversationName(selected)}
            encrypted={encrypted}
            onClose={() => setMessageSearchOpen(false)}
            onSelect={(messageId) => {
              setMessageFocus((old) => ({
                id: messageId,
                request: (old?.request || 0) + 1,
              }));
              setMessageSearchOpen(false);
            }}
            returnFocus={() => messageSearchTrigger.current}
            onAccessDenied={revoke}
          />
        )}
        {creating && <GroupCreateModal onClose={() => setCreating(false)} />}
        {newDirect && (
          <NewDirectChatModal onClose={() => setNewDirect(false)} />
        )}
      </section>
    </PersonalPeerPresenceProvider>
  );
}

/**
 * Выбирает название группы или имя собеседника.
 *
 * @param conversation — Сведения о текущей переписке.
 */
export function conversationName(conversation: PersonalConversation) {
  return conversation.type === "group"
    ? conversation.name
    : conversation.peer.displayName;
}
