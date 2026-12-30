import { validateAuthProviders } from "./auth-policy.ts";
import {
  checkEncryptedMetadata,
  decryptAttachment,
  opaqueAttachment,
} from "./e2ee/attachments.ts";
import type {
  PersonalPage,
  PersonalConversation,
  PersonalPeer,
  ConversationUserProfile,
  DirectConversation,
  DirectConversationHideReceipt,
  DirectCall,
  GroupConversation,
  GroupMember,
  GroupRole,
  ConversationFilters,
  PersonalFolder,
  FolderTarget,
  FolderPage,
  FolderItemFilters,
} from "./types";
import type {
  Conference,
  ConferenceStatus,
  Invite,
  Item,
  Items,
  LoginResponse,
  AuthProviders,
  Participant,
  PersonalPeerPresence,
  User,
  ProfileUpdate,
  ParticipantMediaState,
  ModerationAction,
  ConferenceRecording,
  ConferenceFilters,
  ConferenceInput,
  ConferenceHistory,
  CursorItems,
  ChatPage,
  ChatMessage,
  MessageReaction,
  MessageReactionEmoji,
  ChatReadState,
  ChatAttachment,
  NotificationsPage,
  Notification,
  NotificationPreferences,
  IntegrationCapabilities,
  CalendarConnection,
  CalendarSync,
  OffsetPage,
  SearchFilters,
  SearchResult,
  RecordingMode,
  CapabilitiesResponse,
  AdminSummary,
  InvitationUser,
  ConferenceInvitation,
  ConferenceChatInfo,
  ConferenceChatPreferences,
  ConferenceChatMaterial,
  ConferenceChatMember,
} from "./types";

let accessToken: string | null = null;
let identityVersion = 0;
type SessionRecovery = (
  usedToken: string,
  reason?: "blocked",
) => boolean | void | Promise<boolean | void>;
/** Возвращает отказ до установки обработчика восстановления сеанса. */
let invalidSession: SessionRecovery = () => false;

/** Возвращает текущий токен доступа. */
export function getAccessToken(): string | null {
  return accessToken;
}

/**
 * Возвращает false, если учетная запись была изменена во время обработки старого запроса.
 *
 * @param usedToken — Токен, с которым отправлялся запрос.
 * @param version — Версия сеанса авторизации.
 */
async function recoverSession(
  usedToken: string,
  version: number,
): Promise<boolean> {
  const recovered = await invalidSession(usedToken);
  return recovered === true && !!accessToken && version === identityVersion;
}

/**
 * configureAuth сохраняет текущий токен и обработчик ответа 401; обработчик получает именно токен, использованный неудачным запросом.
 *
 * @args
 *   - token (string | null) — токен текущей авторизации; null отключает авторизованные запросы.
 *   - onInvalid ((usedToken: string) => void) — обработчик отказа авторизации с использованным токеном (необязательный параметр).
 */
export function configureAuth(
  token: string | null,
  onInvalid?: SessionRecovery,
) {
  if (token === null) identityVersion++;
  accessToken = token;
  if (onInvalid) invalidSession = onInvalid;
}
/**
 * ApiError связывает HTTP-статус с понятным пользователю сообщением ошибки API.
 *
 * @params:
 *   - constructor — создаёт экземпляр класса с переданными параметрами.
 */
export class ApiError extends Error {
  status: number;
  reason?: string;

  /**
   * constructor создаёт ошибку API с HTTP-статусом и понятным сообщением.
   *
   * @args
   *   - status (number) — HTTP-статус либо состояние встречи.
   *   - message (string) — понятный текст ошибки или сообщение операции.
   *   - reason — причина отказа.
   *
   * @returns инициализированный экземпляр текущего класса.
   */
  constructor(status: number, message: string, reason?: string) {
    super(message);
    this.status = status;
    this.reason = reason;
    this.name = "ApiError";
  }
}
/**
 * Распознаёт ошибку блокировки аккаунта.
 *
 * @param error — Ошибка операции.
 */
export function isAccountBlocked(error: unknown): error is ApiError {
  return (
    error instanceof ApiError &&
    error.status === 403 &&
    error.reason === "account blocked"
  );
}

/**
 * Извлекает сообщение об ошибке из тела ответа.
 *
 * @param data — Тело ответа сервера с описанием ошибки.
 */
function responseMessage(data: unknown): string {
  return data &&
    typeof data === "object" &&
    "message" in data &&
    typeof data.message === "string"
    ? data.message
    : "";
}

/**
 * Отклоняет запрос заблокированной учётной записи с проверкой версии сеанса.
 *
 * @param usedToken — Токен, с которым отправлялся запрос.
 * @param version — Версия сеанса авторизации.
 * @param message — Текст уведомления о блокировке.
 */
async function rejectBlockedSession(
  usedToken: string | null,
  version: number,
  message: string,
) {
  if (
    message === "account blocked" &&
    usedToken &&
    accessToken === usedToken &&
    version === identityVersion
  )
    await invalidSession(usedToken, "blocked");
}
const messages: Record<string, string> = {
  "browser account limit reached":
    "Можно подключить до 5 аккаунтов. Сначала выйдите из одного из них.",
  "incorrect account password": "Неверный пароль текущего аккаунта.",
  "leave active calls before deleting account":
    "Сначала завершите звонки и выйдите из конференций на всех устройствах.",
  "transfer group ownership and close meetings before deleting account":
    "Сначала передайте владение группами (или удалите их), завершите или отмените созданные встречи.",
  "user is already in a call":
    "Пользователь уже разговаривает. Попробуйте позвонить позже.",
  "call is no longer ringing": "На звонок уже ответили или он завершён.",
  "call request already used":
    "Этот запрос звонка уже обработан. Начните новый звонок.",
  "password must contain 8 to 128 characters":
    "Пароль должен содержать от 8 до 128 символов.",
  "invalid email or password": "Неверный email или пароль.",
  "account blocked": "Аккаунт заблокирован.",
  "password recovery unavailable":
    "Восстановление пароля недоступно. Обратитесь к администратору сервиса.",
  "invalid or expired password reset link":
    "Ссылка недействительна, уже использована или срок её действия истёк. Запросите новую ссылку.",
  "email is already registered":
    "Пользователь с таким email уже есть в системе.",
  "email verification required":
    "Подтвердите email по ссылке из письма, чтобы войти.",
  "invalid or expired verification link":
    "Ссылка недействительна или срок её действия истёк. Запросите новое письмо.",
  "conference is closed": "Эта конференция уже завершена или отменена.",
  "conference status does not allow this transition":
    "Состояние конференции изменилось. Обновите страницу.",
  "inviteCode is required for a new membership":
    "Для входа в эту конференцию нужна ссылка-приглашение.",
  "conference is read-only":
    "Встреча завершена. Чат доступен только для чтения.",
  "recording is already active":
    "Запись уже запущена. Дождитесь завершения текущей записи перед запуском новой.",
  "recording is still being processed":
    "Сначала остановите запись и дождитесь завершения её обработки.",
  "recording deletion timed out":
    "Удаление заняло слишком много времени. Попробуйте ещё раз.",
};
const statuses: Record<number, string> = {
  400: "Проверьте данные запроса.",
  401: "Войдите в аккаунт. Возможно, срок сессии истёк.",
  403: "У вас нет доступа к этому действию.",
  404: "Конференция или приглашение не найдены.",
  409: "Действие недоступно в текущем состоянии.",
  413: "Файл превышает допустимый размер на этом сервере.",
  422: "Проверьте введённые данные.",
  429: "Слишком много попыток. Подождите минуту и попробуйте снова.",
  500: "Сервис временно недоступен. Попробуйте позже.",
};
/**
 * errorMessage выбирает безопасный текст ошибки API или сообщение о недоступной сети.
 *
 * @args
 *   - error (unknown) — пойманная ошибка API или сети.
 *
 * @returns string — безопасный текст для отображения ошибки пользователю.
 */
export function errorMessage(error: unknown): string {
  if (error instanceof ApiError) return error.message;
  return "Не удалось связаться с сервером. Проверьте подключение и попробуйте снова.";
}

/**
 * Отмена чтения тела остаётся отменой: она не запускает восстановление сессии.
 *
 * @param response — Ответ сервера.
 */
async function responseJSON(response: Response): Promise<unknown> {
  try {
    return await response.json();
  } catch (error) {
    if (error instanceof Error && error.name === "AbortError") throw error;
    return null;
  }
}
/**
 * request отправляет JSON-запрос к API, добавляет Bearer-токен для приватного маршрута и проверяет ответ; при 401 уведомляет владельца использованной сессии.
 *
 * @args
 *   - path (string) — локальный путь API без базового префикса.
 *   - options ({ body?: unknown; method?: string; signal?: AbortSignal; public?: boolean; }) — метод, тело, отмена и признаки авторизации запроса (по умолчанию {}).
 *   - retry — разрешить повтор запроса.
 *
 * @returns Promise<T> — Promise с результатом описанной асинхронной операции; отказ передаётся через отклонение Promise.
 */
export async function request<T>(
  path: string,
  options: {
    body?: unknown;
    method?: string;
    signal?: AbortSignal;
    public?: boolean;
    sessionCookie?: boolean;
    recover?: boolean;
    token?: string | null;
  } = {},
  retry = true,
): Promise<T> {
  const usedToken =
    options.token !== undefined
      ? options.token
      : options.public
        ? null
        : accessToken;
  const version = identityVersion;
  const headers = new Headers({ Accept: "application/json" });
  if (options.body !== undefined)
    headers.set("Content-Type", "application/json");
  if (usedToken) headers.set("Authorization", `Bearer ${usedToken}`);
  const response = await fetch(`/api/v1${path}`, {
    method: options.method || "GET",
    headers,
    body: options.body === undefined ? undefined : JSON.stringify(options.body),
    signal: options.signal,
    credentials: options.sessionCookie ? "same-origin" : "omit",
  });
  options.signal?.throwIfAborted();
  if (usedToken && version !== identityVersion) {
    await response.body?.cancel().catch(() => {});
    throw new ApiError(409, "Аккаунт изменился. Повторите действие.");
  }
  if (response.status === 204) return undefined as T;
  const data = await responseJSON(response);
  options.signal?.throwIfAborted();
  if (usedToken && version !== identityVersion)
    throw new ApiError(409, "Аккаунт изменился. Повторите действие.");
  if (!response.ok) {
    const message = responseMessage(data);
    if (response.status === 403)
      await rejectBlockedSession(usedToken, version, message);
    if (
      response.status === 401 &&
      usedToken &&
      retry &&
      options.recover !== false
    ) {
      if (await recoverSession(usedToken, version)) {
        options.signal?.throwIfAborted();
        return request<T>(path, options, false);
      }
    }
    throw new ApiError(
      response.status,
      messages[message] ||
        statuses[response.status] ||
        "Не удалось выполнить запрос.",
      message,
    );
  }
  if (!data) throw new ApiError(502, "Сервер вернул некорректный ответ.");
  return data as T;
}

/**
 * Для приватных байтов используется тот же механизм обновления сеанса и защиты от смены учетной записи, что и для JSON.
 *
 * @param path — Путь к запрашиваемому ресурсу.
 * @param options — Параметры запроса.
 * @param retry — Разрешить повтор запроса.
 */
export async function binaryRequest(
  path: string,
  options: { method?: string; body?: File; signal?: AbortSignal } = {},
  retry = true,
): Promise<Response> {
  const usedToken = accessToken,
    version = identityVersion;
  const headers = new Headers({
    Accept: "application/octet-stream, image/png, image/jpeg, application/json",
  });
  if (usedToken) headers.set("Authorization", `Bearer ${usedToken}`);
  if (options.body) headers.set("Content-Type", options.body.type);
  const response = await fetch(`/api/v1${path}`, {
    method: options.method || "GET",
    body: options.body,
    headers,
    credentials: "omit",
    signal: options.signal,
  });
  if (version !== identityVersion) {
    await response.body?.cancel();
    throw new DOMException("Account changed", "AbortError");
  }
  if (!response.ok) {
    const data = await responseJSON(response);
    options.signal?.throwIfAborted();
    if (version !== identityVersion)
      throw new DOMException("Account changed", "AbortError");
    const message = responseMessage(data);
    if (response.status === 403)
      await rejectBlockedSession(usedToken, version, message);
    if (
      response.status === 401 &&
      usedToken &&
      retry &&
      (await recoverSession(usedToken, version))
    ) {
      options.signal?.throwIfAborted();
      return binaryRequest(path, options, false);
    }
    throw new ApiError(
      response.status,
      messages[message] ||
        statuses[response.status] ||
        "Не удалось загрузить файл.",
      message,
    );
  }
  return response;
}

/**
 * Ответ загрузки остаётся привязанным к аккаунту до полного чтения JSON.
 *
 * @param path — Путь к запрашиваемому ресурсу.
 * @param file — Исходный файл фотографии.
 * @param signal — Сигнал отмены операции.
 */
async function uploadAvatar<T>(
  path: string,
  file: File,
  signal?: AbortSignal,
): Promise<T> {
  if (
    !file.size ||
    file.size > 2 * 1024 * 1024 ||
    !["image/png", "image/jpeg"].includes(file.type)
  )
    throw new ApiError(400, "Выберите PNG или JPEG размером до 2 МБ.");
  const version = identityVersion;
  const response = await binaryRequest(path, {
    method: "PUT",
    body: file,
    signal,
  });
  const data = await responseJSON(response);
  signal?.throwIfAborted();
  if (version !== identityVersion)
    throw new DOMException("Account changed", "AbortError");
  if (!data) throw new ApiError(502, "Сервер вернул некорректный ответ.");
  return data as T;
}

/**
 * Скачивает закрытый файл с проверкой типа и размера.
 *
 * @param path — Путь к запрашиваемому ресурсу.
 * @param signal — Сигнал отмены операции.
 * @param maxBytes — Предельный размер в байтах.
 * @param imageOnly — Принимать только изображения.
 */
async function privateBlob(
  path: string,
  signal: AbortSignal | undefined,
  maxBytes: number,
  imageOnly = false,
): Promise<Blob> {
  const version = identityVersion;
  const response = await binaryRequest(path, { signal });
  const mime =
    response.headers.get("Content-Type")?.split(";")[0] ||
    "application/octet-stream";
  if (imageOnly && !["image/png", "image/jpeg"].includes(mime)) {
    await response.body?.cancel();
    throw new ApiError(502, "Некорректное изображение.");
  }
  return readPrivateBlob(response, signal, maxBytes, version, mime);
}

/**
 * Читает тело ответа в пределах лимита и проверяет актуальность сеанса.
 *
 * @param response — Ответ сервера.
 * @param signal — Сигнал отмены операции.
 * @param maxBytes — Предельный размер в байтах.
 * @param version — Версия сеанса авторизации.
 * @param mime — Ожидаемый тип содержимого файла.
 */
async function readPrivateBlob(
  response: Response,
  signal: AbortSignal | undefined,
  maxBytes: number,
  version: number,
  mime: string,
): Promise<Blob> {
  const reader = response.body?.getReader();
  if (!reader) throw new ApiError(502, "Файл недоступен.");
  const parts: Uint8Array<ArrayBuffer>[] = [];
  let size = 0;
  try {
    for (;;) {
      signal?.throwIfAborted();
      const { done, value } = await reader.read();
      signal?.throwIfAborted();
      if (version !== identityVersion)
        throw new DOMException("Account changed", "AbortError");
      if (done) break;
      size += value.byteLength;
      if (size > maxBytes)
        throw new ApiError(413, "Файл превышает допустимый размер.");
      parts.push(new Uint8Array(value));
    }
    return new Blob(parts, { type: mime });
  } catch (error) {
    await reader.cancel().catch(() => {});
    throw error;
  } finally {
    reader.releaseLock();
  }
}
export const api = {
  /**
   * Загружает правила для вложений чата.
   *
   * @param signal — Сигнал отмены операции.
   */
  attachmentPolicy: (signal?: AbortSignal) =>
    request<{ maxBytes: number }>("/attachments/policy", { signal }),
  /**
   * Запрашивает папки пользователя с отметками для выбранного объекта.
   *
   * @param target — Объект для проверки его принадлежности к папкам.
   * @param signal — Сигнал отмены операции.
   */
  folders: (target?: FolderTarget, signal?: AbortSignal) =>
    request<Items<PersonalFolder>>(
      `/folders${target ? `?${new URLSearchParams({ itemKind: target.type, itemId: target.id })}` : ""}`,
      { signal },
    ),
  /**
   * Запрашивает сведения о папке.
   *
   * @param id — Идентификатор папки.
   * @param signal — Сигнал отмены операции.
   */
  folder: (id: string, signal?: AbortSignal) =>
    request<Item<PersonalFolder>>(`/folders/${encodeURIComponent(id)}`, {
      signal,
    }),
  /**
   * Создаёт личную папку.
   *
   * @param name — Название папки.
   * @param signal — Сигнал отмены операции.
   */
  createFolder: (name: string, signal?: AbortSignal) =>
    request<Item<PersonalFolder>>("/folders", {
      method: "POST",
      body: { name },
      signal,
    }),
  /**
   * Изменяет название папки.
   *
   * @param id — Идентификатор папки.
   * @param name — Название папки.
   * @param signal — Сигнал отмены операции.
   */
  renameFolder: (id: string, name: string, signal?: AbortSignal) =>
    request<Item<PersonalFolder>>(`/folders/${encodeURIComponent(id)}`, {
      method: "PATCH",
      body: { name },
      signal,
    }),
  /**
   * Удаляет папку из списка пользователя.
   *
   * @param id — Идентификатор папки.
   * @param signal — Сигнал отмены операции.
   */
  deleteFolder: (id: string, signal?: AbortSignal) =>
    request<{ status: string }>(`/folders/${encodeURIComponent(id)}`, {
      method: "DELETE",
      signal,
    }),
  /**
   * Сохраняет порядок папок.
   *
   * @param ids — Идентификаторы папок в новом порядке.
   * @param signal — Сигнал отмены операции.
   */
  orderFolders: (ids: string[], signal?: AbortSignal) =>
    request<Items<PersonalFolder>>("/folders/order", {
      method: "PUT",
      body: { ids },
      signal,
    }),
  /**
   * Запрашивает следующую страницу содержимого папки.
   *
   * @param id — Идентификатор папки.
   * @param filters — Условия отбора элементов списка.
   * @param before — Курсор для загрузки более ранних элементов.
   * @param signal — Сигнал отмены операции.
   */
  folderItems: (
    id: string,
    filters: FolderItemFilters,
    before?: string,
    signal?: AbortSignal,
  ) =>
    request<FolderPage>(
      `/folders/${encodeURIComponent(id)}/items?${new URLSearchParams({ limit: "50", type: filters.type, ...(filters.search ? { search: filters.search } : {}), ...(before ? { before } : {}) })}`,
      { signal },
    ),
  /**
   * Загружает объекты, доступные для добавления в папку.
   *
   * @param folderId — Идентификатор папки.
   * @param filters — Условия отбора элементов списка.
   * @param before — Курсор для загрузки более ранних элементов.
   * @param signal — Сигнал отмены операции.
   */
  folderCandidates: (
    folderId: string,
    filters: FolderItemFilters,
    before?: string,
    signal?: AbortSignal,
  ) =>
    request<FolderPage>(
      `/folder-items?${new URLSearchParams({ limit: "50", folderId, type: filters.type, ...(filters.search ? { search: filters.search } : {}), ...(before ? { before } : {}) })}`,
      { signal },
    ),
  /**
   * Добавляет объект в папку или исключает его из неё.
   *
   * @param id — Идентификатор папки.
   * @param target — Объект, который связывают с папкой.
   * @param present — Должен ли объект находиться в папке.
   * @param signal — Сигнал отмены операции.
   */
  setFolderItem: (
    id: string,
    target: FolderTarget,
    present: boolean,
    signal?: AbortSignal,
  ) =>
    request<Item<PersonalFolder>>(
      `/folders/${encodeURIComponent(id)}/items/${target.type}/${encodeURIComponent(target.id)}`,
      { method: present ? "PUT" : "DELETE", signal },
    ),
  /**
   * Читает эффективные серверные функции без адресов и секретов провайдеров.
   *
   * @param signal — Сигнал отмены операции.
   */
  capabilities: (signal?: AbortSignal) =>
    request<CapabilitiesResponse>("/capabilities", { signal }),
  /**
   * Читает безопасную диагностическую сводку по отдельному праву пользовательской учётной записи.
   *
   * @param signal — Сигнал отмены операции.
   */
  adminSummary: (signal?: AbortSignal) =>
    request<Item<AdminSummary>>("/platform/summary", { signal }),
  /**
   * myConferences читает страницу встреч пользователя с серверными фильтрами и курсором продолжения.
   *
   * @args
   *   - filters (ConferenceFilters) — серверные фильтры списка встреч (по умолчанию {}).
   *   - cursor (string) — непрозрачный курсор продолжения страницы (необязательный параметр).
   *   - signal (AbortSignal) — сигнал отмены запроса или потока (необязательный параметр).
   *
   * @returns Promise с проверенным ответом API; сетевые ошибки и отказ сервера отклоняют Promise.
   */
  myConferences: (
    filters: ConferenceFilters = {},
    cursor?: string,
    signal?: AbortSignal,
  ) => {
    const params = new URLSearchParams({ limit: "20" });
    for (const [key, value] of Object.entries(filters))
      if (value) params.set(key, value);
    if (cursor) params.set("cursor", cursor);
    return request<CursorItems<Conference>>(`/me/conferences?${params}`, {
      signal,
    });
  },
  /**
   * Возвращает страницу встреч пользователя по фильтрам и смещению.
   *
   * @param filters — Условия отбора элементов списка.
   * @param offset — Число пропускаемых элементов.
   * @param limit — Максимальное число элементов страницы.
   * @param signal — Сигнал отмены операции.
   */
  myConferencesPage: (
    filters: ConferenceFilters & { q?: string },
    offset: number,
    limit: number,
    signal?: AbortSignal,
  ) => {
    const params = new URLSearchParams({
      offset: String(offset),
      limit: String(limit),
    });
    for (const [key, value] of Object.entries(filters))
      if (value) params.set(key, value);
    return request<OffsetPage<Conference>>(`/me/conferences?${params}`, {
      signal,
    });
  },
  /**
   * myMembership читает собственное членство и состояние допуска в конференции.
   *
   * @args
   *   - id (string) — идентификатор конференции.
   *   - signal (AbortSignal) — сигнал отмены запроса или потока (необязательный параметр).
   *
   * @returns Promise с проверенным ответом API; сетевые ошибки и отказ сервера отклоняют Promise.
   */
  myMembership: (id: string, signal?: AbortSignal) =>
    request<Item<Participant>>(
      `/conferences/${encodeURIComponent(id)}/participants/me`,
      { signal },
    ),
  /**
   * Выполняет поиск зарегистрированных учетных записей в рамках процесса приглашения на санкционированное собрание.
   *
   * @param id — Идентификатор конференции.
   * @param query — Поисковая строка для подбора участников.
   * @param signal — Сигнал отмены операции.
   */
  invitationUsers: (id: string, query: string, signal?: AbortSignal) =>
    request<Items<InvitationUser>>(
      `/conferences/${encodeURIComponent(id)}/invitation-users?${new URLSearchParams({ query })}`,
      { signal },
    ),
  /**
   * Ставит в очередь электронные письма с приглашениями на собрание и уведомлениями для учетных записей получателей.
   *
   * @param id — Идентификатор конференции.
   * @param recipients — Выбранные получатели приглашения.
   */
  inviteParticipants: (
    id: string,
    recipients: { emails?: string[]; userIds?: string[] },
  ) =>
    request<Items<ConferenceInvitation>>(
      `/conferences/${encodeURIComponent(id)}/invitations`,
      { method: "POST", body: recipients },
    ),
  /**
   * admit отправляет решение организатора о допуске или отклонении участника.
   *
   * @args
   *   - id (string) — идентификатор конференции.
   *   - participantId (string) — идентификатор членства целевого участника.
   *   - decision ("admit" | "reject") — решение admit или reject.
   *
   * @returns Promise с проверенным ответом API; сетевые ошибки и отказ сервера отклоняют Promise.
   */
  admit: (id: string, participantId: string, decision: "admit" | "reject") =>
    request<Item<Participant>>(
      `/conferences/${encodeURIComponent(id)}/participants/${encodeURIComponent(participantId)}/admission`,
      { method: "POST", body: { decision } },
    ),
  /**
   * schedule изменяет UTC-расписание ещё не начавшейся встречи.
   *
   * @args
   *   - id (string) — идентификатор конференции.
   *   - scheduledAt (string) — однозначная ISO-временная отметка встречи.
   *   - plannedDurationMin (number | null) — длительность в минутах либо null, если она не указана.
   *
   * @returns Promise с проверенным ответом API; сетевые ошибки и отказ сервера отклоняют Promise.
   */
  schedule: (
    id: string,
    scheduledAt: string,
    plannedDurationMin: number | null,
  ) =>
    request<Item<Conference>>(
      `/conferences/${encodeURIComponent(id)}/schedule`,
      { method: "PUT", body: { scheduledAt, plannedDurationMin } },
    ),
  /**
   * history читает авторизованную сводку завершённой встречи и её записей.
   *
   * @args
   *   - id (string) — идентификатор конференции.
   *   - signal (AbortSignal) — сигнал отмены запроса или потока (необязательный параметр).
   *
   * @returns Promise с проверенным ответом API; сетевые ошибки и отказ сервера отклоняют Promise.
   */
  history: (id: string, signal?: AbortSignal) =>
    request<Item<ConferenceHistory>>(
      `/conferences/${encodeURIComponent(id)}/history`,
      { signal },
    ),
  /**
   * wsTicket запрашивает краткоживущий одноразовый билет подключения к комнате.
   *
   * @args
   *   - id (string) — идентификатор конференции.
   *   - signal (AbortSignal) — сигнал отмены запроса или потока (необязательный параметр).
   *   - clientId — идентификатор экземпляра приложения.
   *
   * @returns Promise с проверенным ответом API; сетевые ошибки и отказ сервера отклоняют Promise.
   */
  wsTicket: (id: string, signal?: AbortSignal, clientId?: string) =>
    request<{ ticket: string; expiresAt: string }>(
      `/conferences/${encodeURIComponent(id)}/ws-ticket`,
      { method: "POST", signal, ...(clientId ? { body: { clientId } } : {}) },
    ),
  /**
   * iceConfig читает доступные настройки ICE для установления WebRTC-соединения.
   *
   * @args
   *   - signal (AbortSignal) — сигнал отмены запроса или потока (необязательный параметр).
   *
   * @returns Promise с проверенным ответом API; сетевые ошибки и отказ сервера отклоняют Promise.
   */
  iceConfig: (signal?: AbortSignal) =>
    request<{ iceServers: RTCIceServer[] }>("/webrtc/config", { signal }),
  /**
   * register отправляет данные регистрации с нормализацией необязательного отображаемого имени.
   *
   * @args
   *   - email (string) — адрес электронной почты.
   *   - password (string) — пароль из формы; не предназначен для журналирования.
   *   - displayName (string) — необязательное отображаемое имя пользователя.
   *
   * @returns Promise с проверенным ответом API; сетевые ошибки и отказ сервера отклоняют Promise.
   */
  register: (email: string, password: string, displayName: string) =>
    request<{ user: User }>("/auth/register", {
      method: "POST",
      body: { email, password, displayName: displayName.trim() || null },
      public: true,
    }),
  /**
   * Запрашивает письмо для сброса пароля.
   *
   * @param email — Почтовый адрес пользователя.
   * @param signal — Сигнал отмены операции.
   */
  recoverPassword: (email: string, signal?: AbortSignal) =>
    request<{ status: string }>("/auth/password-recovery", {
      method: "POST",
      body: { email },
      public: true,
      signal,
    }),
  /**
   * Устанавливает новый пароль по одноразовой ссылке.
   *
   * @param token — Токен подтверждения из ссылки.
   * @param password — Пароль из формы пользователя.
   * @param signal — Сигнал отмены операции.
   */
  resetPassword: (token: string, password: string, signal?: AbortSignal) =>
    request<{ status: string }>("/auth/reset-password", {
      method: "POST",
      body: { token, password },
      public: true,
      signal,
    }),
  /**
   * Подтверждает адрес электронной почты.
   *
   * @param token — Токен подтверждения из ссылки.
   * @param signal — Сигнал отмены операции.
   */
  verifyEmail: (token: string, signal?: AbortSignal) =>
    request<{ status: string }>("/auth/verify-email", {
      method: "POST",
      body: { token },
      public: true,
      signal,
    }),
  /**
   * Повторно запрашивает письмо для подтверждения адреса.
   *
   * @param email — Почтовый адрес пользователя.
   * @param signal — Сигнал отмены операции.
   */
  resendVerification: (email: string, signal?: AbortSignal) =>
    request<{ status: string }>("/auth/verify-email/resend", {
      method: "POST",
      body: { email },
      public: true,
      signal,
    }),
  /**
   * login отправляет учётные данные и получает токен и сведения пользователя.
   *
   * @args
   *   - email (string) — адрес электронной почты.
   *   - password (string) — пароль из формы; не предназначен для журналирования.
   *   - signal — сигнал отмены операции.
   *
   * @returns Promise с проверенным ответом API; сетевые ошибки и отказ сервера отклоняют Promise.
   */
  login: (email: string, password: string, signal?: AbortSignal) =>
    request<LoginResponse>("/auth/login", {
      method: "POST",
      body: { email, password },
      public: true,
      sessionCookie: true,
      signal,
    }),
  /**
   * Запрашивает доступные способы входа.
   *
   * @param signal — Сигнал отмены операции.
   */
  authProviders: (signal?: AbortSignal) =>
    request<AuthProviders>("/auth/providers", { public: true, signal }).then(
      validateAuthProviders,
    ),
  /**
   * Авторизует пользователя через LDAP.
   *
   * @param login — Имя пользователя в каталоге LDAP.
   * @param password — Пароль из формы пользователя.
   * @param signal — Сигнал отмены операции.
   */
  ldapLogin: (login: string, password: string, signal?: AbortSignal) =>
    request<LoginResponse>("/auth/ldap/login", {
      method: "POST",
      body: { login, password },
      public: true,
      sessionCookie: true,
      signal,
    }),
  /**
   * Восстанавливает учетную запись с помощью постоянного cookie-файла HttpOnly.
   *
   * @param signal — Сигнал отмены операции.
   * @param userId — Идентификатор пользователя.
   */
  refreshSession: (signal?: AbortSignal, userId?: string) =>
    request<LoginResponse>("/auth/refresh", {
      method: "POST",
      body: userId ? { userId } : {},
      public: true,
      sessionCookie: true,
      recover: false,
      signal,
    }),
  /**
   * Преобразует ранее использовавшийся токен учетной записи в постоянный сеанс.
   *
   * @param signal — Сигнал отмены операции.
   */
  establishSession: (signal?: AbortSignal) =>
    request<LoginResponse>("/auth/session", {
      method: "POST",
      body: {},
      sessionCookie: true,
      recover: false,
      signal,
    }),
  /**
   * me читает публичные сведения текущей авторизованной учётной записи.
   *
   * @args
   *   - signal (AbortSignal) — сигнал отмены запроса или потока (необязательный параметр).
   *
   * @returns Promise с проверенным ответом API; сетевые ошибки и отказ сервера отклоняют Promise.
   */
  me: (signal?: AbortSignal) => request<{ user: User }>("/auth/me", { signal }),
  /**
   * Сохраняет переданные поля профиля текущего пользователя.
   *
   * @param profile — Изменения профиля пользователя.
   */
  updateProfile: (profile: ProfileUpdate) =>
    request<{ status: string; user: User }>("/auth/me", {
      method: "PATCH",
      body: profile,
    }),
  /**
   * logout отправляет запрос завершения авторизации.
   *
   * @param token — Токен завершаемого сеанса.
   * @param userId — Идентификатор пользователя.
   *
   * @returns Promise с проверенным ответом API; сетевые ошибки и отказ сервера отклоняют Promise.
   */
  logout: (token: string | null = accessToken, userId?: string) =>
    request("/auth/logout", {
      method: "POST",
      body: userId ? { userId } : {},
      token,
      sessionCookie: true,
      recover: false,
    }),
  /**
   * Запрашивает аккаунты, доступные в текущем браузере.
   *
   * @param signal — Сигнал отмены операции.
   */
  accounts: (signal?: AbortSignal) =>
    request<Items<User>>("/auth/accounts/list", {
      method: "POST",
      body: {},
      public: true,
      sessionCookie: true,
      recover: false,
      signal,
    }),
  /**
   * Переключает сеанс на выбранную учётную запись.
   *
   * @param userId — Идентификатор пользователя.
   * @param signal — Сигнал отмены операции.
   */
  switchAccount: (userId: string, signal?: AbortSignal) =>
    request<LoginResponse>("/auth/accounts/switch", {
      method: "POST",
      body: { userId },
      public: true,
      sessionCookie: true,
      recover: false,
      signal,
    }),
  /**
   * Подтверждает удаление текущего аккаунта.
   *
   * @param password — Пароль для подтверждения удаления.
   */
  deleteAccount: (password: string) =>
    request("/auth/me", {
      method: "DELETE",
      body: { password },
      sessionCookie: true,
      recover: false,
    }),
  /**
   * conferences читает ограниченную страницу доступных конференций.
   *
   * @args
   *   - offset — смещение страницы списка (по умолчанию 0).
   *   - signal (AbortSignal) — сигнал отмены запроса или потока (необязательный параметр).
   *
   * @returns Promise с проверенным ответом API; сетевые ошибки и отказ сервера отклоняют Promise.
   */
  conferences: (offset = 0, signal?: AbortSignal) =>
    request<Items<Conference>>(`/conferences?limit=20&offset=${offset}`, {
      signal,
    }),
  /**
   * conference читает разрешённые сведения одной конференции.
   *
   * @args
   *   - id (string) — идентификатор конференции.
   *   - signal (AbortSignal) — сигнал отмены запроса или потока (необязательный параметр).
   *
   * @returns Promise с проверенным ответом API; сетевые ошибки и отказ сервера отклоняют Promise.
   */
  conference: (id: string, signal?: AbortSignal) =>
    request<Item<Conference>>(`/conferences/${encodeURIComponent(id)}`, {
      signal,
    }),
  /**
   * participants читает страницу участников, отфильтрованную сервером по полномочиям текущего пользователя.
   *
   * @args
   *   - id (string) — идентификатор конференции.
   *   - offset — смещение страницы списка (по умолчанию 0).
   *   - signal (AbortSignal) — сигнал отмены запроса или потока (необязательный параметр).
   *
   * @returns Promise с проверенным ответом API; сетевые ошибки и отказ сервера отклоняют Promise.
   */
  participants: (id: string, offset = 0, signal?: AbortSignal) =>
    request<Items<Participant>>(
      `/conferences/${encodeURIComponent(id)}/participants?limit=100&offset=${offset}`,
      { signal },
    ),
  /**
   * Запрашивает участников чата конференции после указанной позиции.
   *
   * @param id — Идентификатор конференции.
   * @param after — Курсор для продолжения списка участников.
   * @param signal — Сигнал отмены операции.
   */
  conferenceChatMembers: (id: string, after?: string, signal?: AbortSignal) =>
    request<CursorItems<ConferenceChatMember>>(
      `/conferences/${encodeURIComponent(id)}/chat/members?limit=50${after ? `&after=${encodeURIComponent(after)}` : ""}`,
      { signal },
    ),
  /**
   * setMediaState сохраняет фактические признаки источников медиа конкретного физического подключения.
   *
   * @args
   *   - id (string) — идентификатор конференции.
   *   - state (ParticipantMediaState) — новое состояние источников медиа.
   *
   * @returns Promise с проверенным ответом API; сетевые ошибки и отказ сервера отклоняют Promise.
   */
  setMediaState: (id: string, state: ParticipantMediaState) =>
    request<Item<Participant>>(
      `/conferences/${encodeURIComponent(id)}/participants/me/media`,
      { method: "PUT", body: state },
    ),
  /**
   * moderate отправляет действие модерации над участником конференции.
   *
   * @args
   *   - id (string) — идентификатор конференции.
   *   - participantId (string) — идентификатор членства целевого участника.
   *   - action (ModerationAction) — разрешённое действие управления либо асинхронная операция.
   *
   * @returns Promise с проверенным ответом API; сетевые ошибки и отказ сервера отклоняют Promise.
   */
  moderate: (id: string, participantId: string, action: ModerationAction) =>
    request<Item<Participant>>(
      `/conferences/${encodeURIComponent(id)}/participants/${encodeURIComponent(participantId)}/moderation`,
      { method: "POST", body: action },
    ),
  /**
   * recordings читает защищённую страницу записей выбранной конференции.
   * @args id — конференция; signal — отмена запроса; pagination — лимит и смещение.
   * Без pagination сохраняет прежний контракт для панели действующей встречи.
   * @return записи и разрешённые backend ссылки на их реальные артефакты.
   */
  recordings: (
    id: string,
    signal?: AbortSignal,
    pagination?: { limit: number; offset: number },
  ) => {
    const params = pagination
      ? new URLSearchParams({
          limit: String(pagination.limit),
          offset: String(pagination.offset),
        })
      : null;
    return request<Items<ConferenceRecording>>(
      `/conferences/${encodeURIComponent(id)}/recordings${params ? `?${params}` : ""}`,
      { signal },
    );
  },
  /**
   * Возвращает страницу доступных записей для воспроизведения.
   *
   * @param id — Идентификатор конференции.
   * @param filters — Условия отбора элементов списка.
   * @param offset — Число пропускаемых элементов.
   * @param limit — Максимальное число элементов страницы.
   * @param signal — Сигнал отмены операции.
   */
  playableRecordingsPage: (
    id: string,
    filters: { sort: "newest" | "oldest"; from?: string },
    offset: number,
    limit: number,
    signal?: AbortSignal,
  ) => {
    const params = new URLSearchParams({
      playable: "true",
      limit: String(limit),
      offset: String(offset),
      sort: filters.sort,
    });
    if (filters.from) params.set("from", filters.from);
    return request<OffsetPage<ConferenceRecording>>(
      `/conferences/${encodeURIComponent(id)}/recordings?${params}`,
      { signal },
    );
  },
  /**
   * Читает отдельную приватную запись, в том числе по ссылке из поиска.
   * @args id, recordingId — идентификаторы встречи и записи; signal — отмена запроса.
   * @return Запись со ссылками, разрешёнными текущему пользователю.
   */
  recording: (id: string, recordingId: string, signal?: AbortSignal) =>
    request<Item<ConferenceRecording>>(
      `/conferences/${encodeURIComponent(id)}/recordings/${encodeURIComponent(recordingId)}`,
      { signal },
    ),
  /**
   * Отправляет запрос удаления записи встречи.
   *
   * @param id — Идентификатор конференции.
   * @param recordingId — Идентификатор записи конференции.
   */
  deleteRecording: (id: string, recordingId: string) =>
    request<{ status: string }>(
      `/conferences/${encodeURIComponent(id)}/recordings/${encodeURIComponent(recordingId)}`,
      { method: "DELETE" },
    ),
  /**
   * Передаёт фильтры полнотекстового поиска с авторизацией в заголовке.
   * @args filters — запрос и UTC-даты; offset — смещение; signal — отмена.
   * @return Страница доступных результатов без выдачи URL хранилища.
   */
  search: (filters: SearchFilters, offset: number, signal?: AbortSignal) => {
    const params = new URLSearchParams({
      q: filters.q,
      source: filters.source,
      limit: "20",
      offset: String(offset),
    });
    if (filters.conferenceId) params.set("conferenceId", filters.conferenceId);
    if (filters.from) params.set("from", filters.from);
    if (filters.to) params.set("to", filters.to);
    if (filters.mode) params.set("mode", filters.mode);
    if (filters.membership) params.set("membership", filters.membership);
    if (filters.participantId)
      params.set("participantId", filters.participantId);
    return request<
      OffsetPage<SearchResult> & {
        effectiveMode?: "keyword";
      }
    >(`/search?${params}`, { signal });
  },
  /**
   * Читает предпочтения внешних уведомлений текущего пользователя.
   * @args signal — необязательная отмена запроса.
   * @return Независимые флаги событий и каналов.
   */
  notificationPreferences: (signal?: AbortSignal) =>
    request<NotificationPreferences>("/notifications/preferences", { signal }),
  /**
   * Сохраняет только явно выбранные пользователем предпочтения.
   * @args body — полный набор флагов без идентификатора другого пользователя.
   * @return Подтверждённые сервером настройки.
   */
  saveNotificationPreferences: (body: NotificationPreferences) =>
    request<NotificationPreferences>("/notifications/preferences", {
      method: "PUT",
      body,
    }),
  /**
   * Читает доступность интеграций без секретов провайдеров.
   * @args signal — отмена запроса.
   * @return Режимы noop/mock/http и доступность OAuth.
   */
  integrationCapabilities: (signal?: AbortSignal) =>
    request<IntegrationCapabilities>("/integrations/capabilities", { signal }),
  /**
   * Перечисляет собственные подключения календаря.
   * @args signal — отмена запроса.
   * @return Безопасные метаданные без OAuth-токенов.
   */
  calendars: (signal?: AbortSignal) =>
    request<Items<CalendarConnection>>("/integrations/calendars", { signal }),
  /**
   * Создаёт демонстрационное подключение только при разрешении сервера.
   * @return Тестовое подключение либо отказ для рабочей среды.
   */
  connectMockCalendar: () =>
    request<Item<CalendarConnection>>("/integrations/calendars/mock", {
      method: "POST",
      body: {},
    }),
  /**
   * Начинает серверный OAuth/PKCE без передачи провайдерского токена в браузер.
   * @args provider — известный серверу адаптер календаря.
   * @return URL выдачи разрешения и одноразовое состояние.
   */
  calendarConnect: (provider: string) =>
    request<{ authUrl: string; state: string }>(
      `/integrations/calendars/${encodeURIComponent(provider)}/connect`,
    ),
  /**
   * Обменивает одноразовый код в контексте действующей пользовательской сессии.
   * @args provider — адаптер; code, state — параметры возврата OAuth.
   * @return Только публичные метаданные подключения.
   */
  calendarCallback: (provider: string, code: string, state: string) =>
    request<Item<CalendarConnection>>(
      `/integrations/calendars/${encodeURIComponent(provider)}/callback`,
      { method: "POST", body: { code, state } },
    ),
  /**
   * Отзывает собственное подключение календаря.
   * @args id — идентификатор подключения, не секрет провайдера.
   * @return Подтверждение 204 без JSON-тела.
   */
  disconnectCalendar: (id: string) =>
    request<void>(`/integrations/calendars/${encodeURIComponent(id)}`, {
      method: "DELETE",
    }),
  /**
   * Читает статус автоматической синхронизации для организатора.
   * @args id — конференция; signal — отмена запроса.
   * @return Состояния календарных событий без credentials.
   */
  calendarSync: (id: string, signal?: AbortSignal) =>
    request<Items<CalendarSync>>(
      `/conferences/${encodeURIComponent(id)}/calendar`,
      { signal },
    ),
  /**
   * startRecording запрашивает начало общей записи конференции.
   *
   * @args
   *   - id (string) — идентификатор конференции.
   *   - mode — режим записи конференции.
   *
   * @returns Promise с проверенным ответом API; сетевые ошибки и отказ сервера отклоняют Promise.
   */
  startRecording: (id: string, mode: RecordingMode = "composite") =>
    request<Item<ConferenceRecording>>(
      `/conferences/${encodeURIComponent(id)}/recordings`,
      { method: "POST", body: { segmentDurationSec: 5, mode } },
    ),
  /**
   * stopRecording запрашивает остановку указанной записи и её последующую финализацию.
   *
   * @args
   *   - id (string) — идентификатор конференции.
   *   - recordingId (string) — идентификатор записи конференции.
   *
   * @returns Promise с проверенным ответом API; сетевые ошибки и отказ сервера отклоняют Promise.
   */
  stopRecording: (id: string, recordingId: string) =>
    request<Item<ConferenceRecording>>(
      `/conferences/${encodeURIComponent(id)}/recordings/${encodeURIComponent(recordingId)}/stop`,
      { method: "POST", body: {} },
    ),
  /**
   * create создаёт немедленную или запланированную встречу по переданным параметрам.
   *
   * @args
   *   - input (string | ConferenceInput) — название либо полный набор параметров встречи.
   *
   * @returns Promise с проверенным ответом API; сетевые ошибки и отказ сервера отклоняют Promise.
   */
  create: (input: string | ConferenceInput) =>
    request<Item<Conference>>("/conferences", {
      method: "POST",
      body: typeof input === "string" ? { title: input } : input,
    }),
  /**
   * transition отправляет разрешённое действие запуска, завершения или отмены встречи.
   *
   * @args
   *   - id (string) — идентификатор конференции.
   *   - action ("start" | "finish" | "cancel") — разрешённое действие управления либо асинхронная операция.
   *
   * @returns Promise с проверенным ответом API; сетевые ошибки и отказ сервера отклоняют Promise.
   */
  transition: (id: string, action: "start" | "finish" | "cancel") =>
    request<Item<Conference>>(
      `/conferences/${encodeURIComponent(id)}/${action}`,
      { method: "POST" },
    ),
  /**
   * membership создаёт или восстанавливает членство текущего пользователя в конференции.
   *
   * @args
   *   - id (string) — идентификатор конференции.
   *   - action ("join" | "leave") — разрешённое действие управления либо асинхронная операция.
   *
   * @returns Promise с проверенным ответом API; сетевые ошибки и отказ сервера отклоняют Promise.
   */
  membership: (id: string, action: "join" | "leave") =>
    request<Item<Participant>>(
      `/conferences/${encodeURIComponent(id)}/${action}`,
      { method: "POST" },
    ),
  /**
   * invite получает ограниченные сведения встречи по коду приглашения.
   *
   * @args
   *   - code (string) — проверенный код приглашения.
   *   - signal (AbortSignal) — сигнал отмены запроса или потока (необязательный параметр).
   *
   * @returns Promise с проверенным ответом API; сетевые ошибки и отказ сервера отклоняют Promise.
   */
  invite: (code: string, signal?: AbortSignal) =>
    request<Item<Invite>>(`/conference-invites/${encodeURIComponent(code)}`, {
      signal,
      public: true,
    }),
  /**
   * Подключает гостя к конференции по коду приглашения.
   *
   * @param code — Код приглашения на встречу.
   * @param displayName — Имя, видимое другим участникам.
   * @param signal — Сигнал отмены операции.
   */
  joinGuest: (code: string, displayName: string, signal?: AbortSignal) =>
    request<LoginResponse & Item<Participant>>(
      `/conference-invites/${encodeURIComponent(code)}/guest`,
      { method: "POST", body: { displayName }, signal },
    ),
  /**
   * joinInvite запрашивает вход авторизованного пользователя по коду приглашения.
   *
   * @args
   *   - code (string) — проверенный код приглашения.
   *
   * @returns Promise с проверенным ответом API; сетевые ошибки и отказ сервера отклоняют Promise.
   */
  joinInvite: (code: string) =>
    request<Item<Participant>>(
      `/conference-invites/${encodeURIComponent(code)}/join`,
      { method: "POST" },
    ),
  /**
   * messages читает страницу постоянных сообщений конференции.
   *
   * @args
   *   - id (string) — идентификатор ресурса или конференции данного запроса.
   *   - before (string) — непрозрачный курсор более ранних сообщений (необязательный параметр).
   *   - signal (AbortSignal) — сигнал отмены запроса или потока (необязательный параметр).
   *
   * @returns Promise с проверенным ответом API; сетевые ошибки и отказ сервера отклоняют Promise.
   */
  ...createChatAPI("conferences"),
  /**
   * Получает сведения о чате встречи.
   *
   * @param id — Идентификатор конференции.
   * @param signal — Сигнал отмены операции.
   */
  conferenceChatInfo: (id: string, signal?: AbortSignal) =>
    request<Item<ConferenceChatInfo>>(
      `/conferences/${encodeURIComponent(id)}/chat/info`,
      { signal },
    ),
  /**
   * Обновляет сведения о чате встречи.
   *
   * @param id — Идентификатор конференции.
   * @param body — Изменения названия и описания чата.
   */
  updateConferenceChatInfo: (
    id: string,
    body: { title?: string; description?: string },
  ) =>
    request<Item<ConferenceChatInfo>>(
      `/conferences/${encodeURIComponent(id)}/chat/info`,
      { method: "PATCH", body },
    ),
  /**
   * Загружает настройки участника для чата встречи.
   *
   * @param id — Идентификатор конференции.
   * @param signal — Сигнал отмены операции.
   */
  conferenceChatPreferences: (id: string, signal?: AbortSignal) =>
    request<Item<ConferenceChatPreferences>>(
      `/conferences/${encodeURIComponent(id)}/chat/preferences`,
      { signal },
    ),
  /**
   * Меняет подписку на уведомления чата встречи.
   *
   * @param id — Идентификатор конференции.
   * @param notificationsEnabled — Включены ли уведомления о новых сообщениях.
   */
  setConferenceChatNotifications: (id: string, notificationsEnabled: boolean) =>
    request<Item<ConferenceChatPreferences>>(
      `/conferences/${encodeURIComponent(id)}/chat/preferences`,
      { method: "PUT", body: { notificationsEnabled } },
    ),
  /**
   * Оформляет выход из чата конференции.
   *
   * @param id — Идентификатор конференции.
   */
  leaveConferenceChat: (id: string) =>
    request(`/conferences/${encodeURIComponent(id)}/chat/membership`, {
      method: "DELETE",
    }),
  /**
   * Ищет сообщения в чате встречи.
   *
   * @param id — Идентификатор конференции.
   * @param q — Текст поискового запроса.
   * @param before — Курсор для загрузки более ранних элементов.
   * @param signal — Сигнал отмены операции.
   */
  searchConferenceChat: (
    id: string,
    q: string,
    before?: string,
    signal?: AbortSignal,
  ) =>
    request<CursorItems<ChatMessage>>(
      `/conferences/${encodeURIComponent(id)}/chat/messages/search?${new URLSearchParams({ q, limit: "20", ...(before ? { before } : {}) })}`,
      { signal },
    ),
  /**
   * Загружает материалы выбранного вида из чата встречи.
   *
   * @param id — Идентификатор конференции.
   * @param kind — Тип материала.
   * @param before — Курсор для загрузки более ранних элементов.
   * @param signal — Сигнал отмены операции.
   */
  conferenceChatMaterials: (
    id: string,
    kind: "image" | "file" | "link",
    before?: string,
    signal?: AbortSignal,
  ) =>
    request<CursorItems<ConferenceChatMaterial>>(
      `/conferences/${encodeURIComponent(id)}/chat/materials?${new URLSearchParams({ kind, limit: "20", ...(before ? { before } : {}) })}`,
      { signal },
    ),
  /**
   * Возвращает страницу закреплённых сообщений встречи.
   *
   * @param id — Идентификатор конференции.
   * @param before — Курсор для загрузки более ранних элементов.
   * @param signal — Сигнал отмены операции.
   */
  conferenceChatPins: (id: string, before?: string, signal?: AbortSignal) =>
    request<CursorItems<ChatMessage>>(
      `/conferences/${encodeURIComponent(id)}/chat/pins?${new URLSearchParams({ limit: "20", ...(before ? { before } : {}) })}`,
      { signal },
    ),
  /**
   * Ставит или снимает отметку важности сообщения встречи.
   *
   * @param id — Идентификатор конференции.
   * @param messageId — Идентификатор сообщения.
   * @param important — Требуемая отметка важности.
   */
  setConferenceChatImportant: (
    id: string,
    messageId: string,
    important: boolean,
  ) =>
    request(
      `/conferences/${encodeURIComponent(id)}/chat/pins/${encodeURIComponent(messageId)}`,
      { method: important ? "PUT" : "DELETE" },
    ),
  /**
   * Загружает фрагмент истории вокруг сообщения встречи.
   *
   * @param id — Идентификатор конференции.
   * @param messageId — Идентификатор сообщения.
   * @param signal — Сигнал отмены операции.
   */
  conferenceChatMessageContext: (
    id: string,
    messageId: string,
    signal?: AbortSignal,
  ) =>
    request<ChatPage>(
      `/conferences/${encodeURIComponent(id)}/chat/messages/${encodeURIComponent(messageId)}/context`,
      { signal },
    ),
  /**
   * Загружает переписки пользователя с учётом фильтров.
   *
   * @param before — Курсор для загрузки более ранних элементов.
   * @param signal — Сигнал отмены операции.
   * @param limit — Максимальное число элементов страницы.
   * @param filters — Условия отбора элементов списка.
   */
  personalConversations: (
    before?: string,
    signal?: AbortSignal,
    limit = 50,
    filters: ConversationFilters = {},
  ) =>
    request<PersonalPage>(
      `/conversations?${new URLSearchParams({ limit: String(limit), ...(before ? { before } : {}), ...(filters.type ? { type: filters.type } : {}), ...(filters.unreadOnly ? { unreadOnly: "true" } : {}), ...(filters.search?.trim() ? { search: filters.search.trim() } : {}) })}`,
      { signal },
    ),
  /**
   * Запрашивает сведения о выбранной переписке.
   *
   * @param id — Идентификатор переписки.
   * @param signal — Сигнал отмены операции.
   */
  personalConversation: (id: string, signal?: AbortSignal) =>
    request<Item<PersonalConversation>>(
      `/conversations/${encodeURIComponent(id)}`,
      { signal },
    ),
  /**
   * Загружает профиль пользователя в контексте переписки.
   *
   * @param id — Идентификатор переписки.
   * @param userId — Идентификатор пользователя.
   * @param signal — Сигнал отмены операции.
   */
  conversationUserProfile: (id: string, userId: string, signal?: AbortSignal) =>
    request<Item<ConversationUserProfile>>(
      `/conversations/${encodeURIComponent(id)}/profiles/${encodeURIComponent(userId)}`,
      { signal },
    ),
  /**
   * Запрашивает материалы переписки по категории.
   *
   * @param id — Идентификатор переписки.
   * @param kind — Тип материала.
   * @param before — Курсор для загрузки более ранних элементов.
   * @param signal — Сигнал отмены операции.
   */
  personalMaterials: (
    id: string,
    kind: "media" | "file" | "link",
    before?: string,
    signal?: AbortSignal,
  ) =>
    request<CursorItems<ConferenceChatMaterial>>(
      `/conversations/${encodeURIComponent(id)}/materials?${new URLSearchParams({ kind, limit: "30", ...(before ? { before } : {}) })}`,
      { signal },
    ),
  /**
   * Пересылает выбранные сообщения.
   *
   * @param id — Идентификатор переписки.
   * @param body — Выбранные сообщения и получатель пересылки.
   * @param signal — Сигнал отмены операции.
   */
  forwardMessages: (
    id: string,
    body: {
      sourceType: "conversation" | "conference";
      sourceId: string;
      messageIds: string[];
      clientRequestId: string;
    },
    signal?: AbortSignal,
  ) =>
    request<{ items: ChatMessage[] }>(
      `/conversations/${encodeURIComponent(id)}/messages/forward`,
      { method: "POST", body, signal },
    ),
  /**
   * Возвращает закреплённые сообщения переписки.
   *
   * @param id — Идентификатор переписки.
   * @param signal — Сигнал отмены операции.
   */
  personalChatPins: (id: string, signal?: AbortSignal) =>
    request<CursorItems<ChatMessage>>(
      `/conversations/${encodeURIComponent(id)}/pins?limit=50`,
      { signal },
    ),
  /**
   * Закрепляет или открепляет сообщение.
   *
   * @param id — Идентификатор переписки.
   * @param messageId — Идентификатор сообщения.
   * @param pinned — Требуемое состояние закрепления сообщения.
   */
  setPersonalChatPin: (id: string, messageId: string, pinned: boolean) =>
    request(
      `/conversations/${encodeURIComponent(id)}/pins/${encodeURIComponent(messageId)}`,
      { method: pinned ? "PUT" : "DELETE" },
    ),
  /** Читает присутствие только собеседника доступной личной переписки, не всей директории пользователей.
   * @args id — идентификатор диалога; signal — отмена запроса при закрытии окна или смене аккаунта.
   * @return Подтверждённые идентификаторы и статус; отказ доступа или сбой сервиса отклоняет Promise.
   */
  personalPeerPresence: (id: string, signal?: AbortSignal) =>
    request<Item<PersonalPeerPresence>>(
      `/conversations/${encodeURIComponent(id)}/peer-presence`,
      { signal },
    ),
  /**
   * Сообщает о начале или окончании набора текста.
   *
   * @param id — Идентификатор переписки.
   * @param typing — Набирает ли пользователь текст.
   */
  setPersonalTyping: (id: string, typing: boolean) =>
    request<void>(`/conversations/${encodeURIComponent(id)}/typing`, {
      method: "POST",
      body: { typing },
      signal: AbortSignal.timeout(2500),
      recover: false,
    }),
  /**
   * Открывает или создаёт диалог с пользователем.
   *
   * @param userId — Идентификатор пользователя.
   * @param signal — Сигнал отмены операции.
   */
  createPersonalConversation: (userId: string, signal?: AbortSignal) =>
    request<Item<DirectConversation>>("/conversations/direct", {
      method: "POST",
      body: { userId },
      signal,
    }),
  /**
   * Сохраняет настройку уведомлений только для текущего участника личного диалога.
   * @args id — идентификатор диалога; notificationsEnabled — требуемое состояние; signal — отмена запроса при закрытии интерфейса.
   * @return Диалог с подтверждённой личной настройкой; отказ доступа или сетевой сбой отклоняет Promise.
   */
  setPersonalConversationNotifications: (
    id: string,
    notificationsEnabled: boolean,
    signal?: AbortSignal,
  ) =>
    request<Item<DirectConversation>>(
      `/conversations/${encodeURIComponent(id)}/preferences`,
      { method: "PATCH", body: { notificationsEnabled }, signal },
    ),
  /**
   * Скрывает прежнюю историю только у текущего пользователя, не удаляя сообщения собеседника.
   * @args id — идентификатор диалога; signal — отмена запроса при закрытии интерфейса.
   * @return Диалог с личным порогом видимых сообщений и обновлённым счётчиком непрочитанных.
   */
  clearPersonalConversationHistory: (id: string, signal?: AbortSignal) =>
    request<Item<DirectConversation>>(
      `/conversations/${encodeURIComponent(id)}/clear-history`,
      { method: "POST", body: {}, signal },
    ),
  /**
   * Удаляет личный диалог из списка текущего пользователя, сохраняя данные собеседника.
   * @args id — идентификатор диалога; signal — отмена запроса при закрытии интерфейса.
   * @return Подтверждение сервера; отказ доступа или сетевой сбой отклоняет Promise.
   */
  hidePersonalConversation: (id: string, signal?: AbortSignal) =>
    request<DirectConversationHideReceipt>(
      `/conversations/${encodeURIComponent(id)}/hide`,
      { method: "POST", body: {}, signal },
    ),
  /**
   * Создаёт групповой чат.
   *
   * @param body — Название и начальный состав группы.
   */
  createGroup: (body: {
    clientRequestId: string;
    name: string;
    description: string;
    memberIds: string[];
  }) =>
    request<Item<GroupConversation>>("/conversations/group", {
      method: "POST",
      body,
    }),
  /**
   * Меняет подписку на уведомления группы.
   *
   * @param id — Идентификатор группового чата.
   * @param notificationsEnabled — Включены ли уведомления о новых сообщениях.
   * @param signal — Сигнал отмены операции.
   */
  setGroupNotifications: (
    id: string,
    notificationsEnabled: boolean,
    signal?: AbortSignal,
  ) =>
    request<Item<GroupConversation>>(
      `/conversations/${encodeURIComponent(id)}/preferences`,
      { method: "PATCH", body: { notificationsEnabled }, signal },
    ),
  /**
   * Обновляет свойства группы.
   *
   * @param id — Идентификатор группового чата.
   * @param body — Изменения профиля группы.
   */
  updateGroup: (id: string, body: { name?: string; description?: string }) =>
    request<Item<GroupConversation>>(
      `/conversations/${encodeURIComponent(id)}`,
      { method: "PATCH", body },
    ),
  /**
   * Запрашивает список участников группы.
   *
   * @param id — Идентификатор группового чата.
   * @param signal — Сигнал отмены операции.
   */
  groupMembers: (id: string, signal?: AbortSignal) =>
    request<Items<GroupMember>>(
      `/conversations/${encodeURIComponent(id)}/members`,
      { signal },
    ),
  /**
   * Добавляет пользователей в группу.
   *
   * @param id — Идентификатор группового чата.
   * @param userIds — Идентификаторы добавляемых пользователей.
   */
  addGroupMembers: (id: string, userIds: string[]) =>
    request<Item<GroupConversation>>(
      `/conversations/${encodeURIComponent(id)}/members`,
      { method: "POST", body: { userIds } },
    ),
  /**
   * Исключает пользователя из группы.
   *
   * @param id — Идентификатор группового чата.
   * @param userId — Идентификатор пользователя.
   */
  removeGroupMember: (id: string, userId: string) =>
    request<Item<GroupConversation>>(
      `/conversations/${encodeURIComponent(id)}/members/${encodeURIComponent(userId)}`,
      { method: "DELETE" },
    ),
  /**
   * Изменяет роль участника группы.
   *
   * @param id — Идентификатор группового чата.
   * @param userId — Идентификатор пользователя.
   * @param role — Роль участника.
   */
  setGroupRole: (
    id: string,
    userId: string,
    role: Exclude<GroupRole, "owner">,
  ) =>
    request<Item<GroupConversation>>(
      `/conversations/${encodeURIComponent(id)}/members/${encodeURIComponent(userId)}`,
      { method: "PATCH", body: { role } },
    ),
  /**
   * Передаёт права владельца группы.
   *
   * @param id — Идентификатор группового чата.
   * @param userId — Идентификатор пользователя.
   */
  transferGroup: (id: string, userId: string) =>
    request<Item<GroupConversation>>(
      `/conversations/${encodeURIComponent(id)}/ownership`,
      { method: "POST", body: { userId } },
    ),
  /**
   * Оформляет выход из группы.
   *
   * @param id — Идентификатор группового чата.
   */
  leaveGroup: (id: string) =>
    request<{ status: string }>(
      `/conversations/${encodeURIComponent(id)}/leave`,
      { method: "POST", body: {} },
    ),
  /**
   * Удаляет групповой чат.
   *
   * @param id — Идентификатор группового чата.
   */
  deleteGroup: (id: string) =>
    request<{ status: string }>(`/conversations/${encodeURIComponent(id)}`, {
      method: "DELETE",
    }),
  /**
   * Скачивает изображение группы.
   *
   * @param id — Идентификатор группового чата.
   * @param signal — Сигнал отмены операции.
   */
  groupAvatar: (id: string, signal?: AbortSignal) =>
    privateBlob(
      `/conversations/${encodeURIComponent(id)}/avatar/content`,
      signal,
      2 * 1024 * 1024,
      true,
    ),
  /**
   * Загружает аватар пользователя.
   *
   * @param id — Идентификатор пользователя.
   * @param signal — Сигнал отмены операции.
   */
  userAvatar: (id: string, signal?: AbortSignal) =>
    privateBlob(
      `/users/${encodeURIComponent(id)}/avatar/content`,
      signal,
      256 * 1024,
      true,
    ),
  /**
   * Заменяет фото текущего профиля.
   *
   * @param file — Исходный файл фотографии.
   * @param signal — Сигнал отмены операции.
   */
  putProfileAvatar: (file: File, signal?: AbortSignal) =>
    uploadAvatar<{ status: string; user: User }>(
      "/auth/me/avatar",
      file,
      signal,
    ),
  /**
   * Удаляет фото текущего профиля.
   *
   * @param signal — Сигнал отмены операции.
   */
  deleteProfileAvatar: (signal?: AbortSignal) =>
    request<{ status: string; user: User }>("/auth/me/avatar", {
      method: "DELETE",
      signal,
    }),
  /**
   * Заменяет аватар группы.
   *
   * @param id — Идентификатор группового чата.
   * @param file — Исходный файл фотографии.
   * @param signal — Сигнал отмены операции.
   */
  putGroupAvatar: (id: string, file: File, signal?: AbortSignal) =>
    uploadAvatar<Item<GroupConversation>>(
      `/conversations/${encodeURIComponent(id)}/avatar`,
      file,
      signal,
    ),
  /**
   * Удаляет аватар группы.
   *
   * @param id — Идентификатор группового чата.
   */
  deleteGroupAvatar: (id: string) =>
    request<Item<GroupConversation>>(
      `/conversations/${encodeURIComponent(id)}/avatar`,
      { method: "DELETE" },
    ),
  /**
   * Ищет пользователей для начала переписки.
   *
   * @param search — Строка поиска пользователя.
   * @param signal — Сигнал отмены операции.
   */
  searchPersonalUsers: (search: string, signal?: AbortSignal) =>
    request<{ items: PersonalPeer[] }>(
      `/users?search=${encodeURIComponent(search)}`,
      { signal },
    ),
  /**
   * Получает одноразовый билет для событий пользователя.
   *
   * @param signal — Сигнал отмены операции.
   */
  userWSTicket: (signal?: AbortSignal) =>
    request<{ ticket: string; expiresAt: string }>("/ws-ticket", {
      method: "POST",
      body: {},
      signal,
    }),
  /**
   * Начинает личный звонок с защитой от повторной отправки.
   *
   * @param targetUserId — Идентификатор вызываемого пользователя.
   * @param clientRequestId — Уникальный идентификатор попытки звонка для повторных запросов.
   * @param clientId — Идентификатор экземпляра приложения.
   * @param signal — Сигнал отмены операции.
   */
  startDirectCall: (
    targetUserId: string,
    clientRequestId: string,
    clientId: string,
    signal?: AbortSignal,
  ) =>
    request<Item<DirectCall>>("/calls", {
      method: "POST",
      body: { targetUserId, clientRequestId, clientId },
      signal,
    }),
  /**
   * Запрашивает текущий личный звонок.
   *
   * @param signal — Сигнал отмены операции.
   */
  activeDirectCall: (signal?: AbortSignal) =>
    request<{ item: DirectCall | null }>("/calls/active", { signal }),
  /**
   * Загружает состояние личного звонка.
   *
   * @param id — Идентификатор личного звонка.
   * @param signal — Сигнал отмены операции.
   */
  directCall: (id: string, signal?: AbortSignal) =>
    request<Item<DirectCall>>(`/calls/${encodeURIComponent(id)}`, { signal }),
  /**
   * Передаёт действие клиента в личном звонке.
   *
   * @param id — Идентификатор личного звонка.
   * @param action — Команда управления звонком.
   * @param clientId — Идентификатор экземпляра приложения.
   * @param signal — Сигнал отмены операции.
   */
  directCallAction: (
    id: string,
    action: "accept" | "decline" | "cancel" | "end" | "heartbeat",
    clientId: string,
    signal?: AbortSignal,
  ) =>
    request<Item<DirectCall>>(`/calls/${encodeURIComponent(id)}/${action}`, {
      method: "POST",
      body: { clientId },
      signal,
    }),
  /**
   * notifications читает страницу личных уведомлений и число непрочитанных.
   *
   * @args
   *   - cursor (string) — непрозрачный курсор продолжения страницы (необязательный параметр).
   *   - signal (AbortSignal) — сигнал отмены запроса или потока (необязательный параметр).
   *   - limit (number) — maximum number of notifications requested (default 30).
   *
   * @returns Promise с проверенным ответом API; сетевые ошибки и отказ сервера отклоняют Promise.
   */
  notifications: (cursor?: string, signal?: AbortSignal, limit = 30) =>
    request<NotificationsPage>(
      `/notifications?limit=${limit}${cursor ? `&cursor=${encodeURIComponent(cursor)}` : ""}`,
      { signal },
    ),
  /**
   * Загружает страницу уведомлений со смещением.
   *
   * @param offset — Число пропускаемых элементов.
   * @param limit — Максимальное число элементов страницы.
   * @param signal — Сигнал отмены операции.
   */
  notificationsPage: (offset: number, limit: number, signal?: AbortSignal) =>
    request<Items<Notification> & { total: number; unreadCount: number }>(
      `/notifications?limit=${limit}&offset=${offset}`,
      { signal },
    ),
  /**
   * readNotification идемпотентно отмечает личное уведомление прочитанным.
   *
   * @args
   *   - id (string) — идентификатор уведомления.
   *
   * @returns Promise с проверенным ответом API; сетевые ошибки и отказ сервера отклоняют Promise.
   */
  readNotification: (id: string) =>
    request<Item<Notification>>(
      `/notifications/${encodeURIComponent(id)}/read`,
      { method: "POST" },
    ),
  /**
   * notificationEvents открывает поток SSE через fetch с JWT в заголовке и поддержкой отмены.
   *
   * @args
   *   - signal (AbortSignal) — сигнал отмены запроса или потока.
   *
   * @returns Ответ сервера с потоком событий уведомлений.
   */
  notificationEvents: async (signal: AbortSignal) => {
    const usedToken = accessToken;
    const version = identityVersion;
    /** Отклоняет события от устаревшего сеанса. */
    const assertCurrent = () => {
      signal.throwIfAborted();
      if (version !== identityVersion)
        throw new DOMException("Account changed", "AbortError");
    };
    /** Открывает поток уведомлений с текущим токеном. */
    const open = async () => {
      assertCurrent();
      const response = await fetch("/api/v1/notifications/events", {
        headers: {
          Accept: "text/event-stream",
          ...(accessToken ? { Authorization: `Bearer ${accessToken}` } : {}),
        },
        credentials: "omit",
        signal,
      });
      try {
        assertCurrent();
      } catch (error) {
        await response.body?.cancel().catch(() => {});
        throw error;
      }
      return response;
    };
    let response = await open();
    if (response.status === 401 && usedToken) {
      // Release the rejected connection before recovery, including recovery failures.
      await response.body?.cancel().catch(() => {});
      if (await recoverSession(usedToken, version)) response = await open();
    }
    if (!response.ok) {
      await response.body?.cancel().catch(() => {});
      throw new ApiError(
        response.status,
        statuses[response.status] || "Уведомления временно недоступны.",
      );
    }
    if (
      !response.body ||
      !response.headers.get("Content-Type")?.startsWith("text/event-stream")
    ) {
      // Reconnect must not leave an unconsumed (possibly endless) body behind.
      await response.body?.cancel().catch(() => {});
      throw new ApiError(502, "Некорректный поток уведомлений.");
    }
    return response;
  },
};
/**
 * uploadAttachment передаёт байты файла через XMLHttpRequest с авторизацией, отслеживает прогресс и поддерживает отмену загрузки.
 *
 * @args
 *   - url (string) — адрес запроса или ресурса.
 *   - file (File) — выбранный пользователем файл для проверки или передачи.
 *   - onProgress ((percent: number) => void) — обработчик процента отправленных данных.
 *   - signal (AbortSignal) — сигнал отмены запроса или потока.
 *   - retry — разрешить повтор запроса.
 *
 * @returns Promise<void> — Promise с результатом описанной асинхронной операции; отказ передаётся через отклонение Promise.
 */
export function uploadAttachment(
  url: string,
  file: File,
  onProgress: /**
   * Показывает ход загрузки вложения.
   *
   * @param percent — Доля отправленного файла в процентах.
   */ (percent: number) => void,
  signal: AbortSignal,
  retry = true,
): Promise<void> {
  const target = new URL(url, window.location.origin);
  if (
    target.origin !== window.location.origin ||
    !/^\/api\/v1\/(conferences|conversations)\/[^/]+\/attachments\/[^/]+\/content$/.test(
      target.pathname,
    ) ||
    target.search ||
    target.hash
  )
    return Promise.reject(new ApiError(502, "Некорректный адрес загрузки."));
  return new Promise(
    /**
     * Организует передачу файла через XMLHttpRequest.
     *
     * @param resolve — Обработчик успешного ответа.
     * @param reject — Обработчик отказа загрузки.
     */ (resolve, reject) => {
      const usedToken = accessToken;
      const version = identityVersion;
      const xhr = new XMLHttpRequest();
      /** Отменяет загрузку вложения через XMLHttpRequest. */
      const abort = () => xhr.abort();
      xhr.open("PUT", target.pathname);
      xhr.timeout = 120000;
      if (usedToken)
        xhr.setRequestHeader("Authorization", `Bearer ${usedToken}`);
      xhr.setRequestHeader(
        "Content-Type",
        file.type || "application/octet-stream",
      );
      /**
       * Передаёт вычисленный процент загрузки файла.
       *
       * @param event — Объём отправленных данных и полный размер файла.
       */
      xhr.upload.onprogress = (event) => {
        if (event.lengthComputable)
          onProgress(Math.round((event.loaded / event.total) * 100));
      };
      /** Проверяет ответ сервера после загрузки вложения. */
      xhr.onload = async () => {
        if (xhr.status === 401 && usedToken && retry) {
          try {
            if (await recoverSession(usedToken, version)) {
              signal.throwIfAborted();
              await uploadAttachment(url, file, onProgress, signal, false);
              resolve();
              return;
            }
          } catch (error) {
            reject(error);
            return;
          }
        }
        if (xhr.status >= 200 && xhr.status < 300) resolve();
        else
          reject(
            new ApiError(
              xhr.status,
              statuses[xhr.status] || "Не удалось загрузить файл.",
            ),
          );
      };
      /** Сообщает о сетевой ошибке или истечении времени загрузки. */
      xhr.onerror = xhr.ontimeout = () =>
        reject(new Error("upload_unavailable"));
      /** Завершает запрос с ошибкой отмены. */
      xhr.onabort = () =>
        reject(new DOMException("Upload aborted", "AbortError"));
      /** Снимает обработчик отмены после завершения запроса. */
      xhr.onloadend = () => signal.removeEventListener("abort", abort);
      signal.addEventListener("abort", abort, { once: true });
      if (signal.aborted) {
        signal.removeEventListener("abort", abort);
        reject(new DOMException("Upload aborted", "AbortError"));
        return;
      }
      xhr.send(file);
    },
  );
}
export const statusLabels: Record<ConferenceStatus, string> = {
  created: "Ожидает начала",
  scheduled: "Запланирована",
  active: "Идёт сейчас",
  finished: "Завершена",
  cancelled: "Отменена",
};

// Обе области используют одни и те же контракты и уровень аутентификации запросов/повторных
// попыток.
type AttachmentPreview = Pick<
  ChatAttachment,
  "id" | "mimeType" | "size" | "status" | "encryptedFile"
>;

/**
 * Проверяет возможность предварительного просмотра вложения.
 *
 * @param file — Метаданные вложения.
 */
export function canPreviewChatAttachment(
  file: Pick<AttachmentPreview, "mimeType" | "size" | "status">,
) {
  return (
    file.status === "attached" &&
    file.size > 0 &&
    file.size <= 10 * 1024 * 1024 &&
    ["image/jpeg", "image/png", "image/webp"].includes(file.mimeType)
  );
}

/**
 * Создаёт клиент для истории и вложений выбранного типа чата.
 *
 * @param namespace — Раздел API для чатов встреч или личных переписок.
 */
export function createChatAPI(namespace: "conferences" | "conversations") {
  /**
   * Строит базовый путь API для переписки.
   *
   * @param id — Идентификатор переписки.
   */
  const base = (id: string) => `/${namespace}/${encodeURIComponent(id)}`;
  /**
   * Возвращает путь к истории сообщений.
   *
   * @param id — Идентификатор переписки.
   */
  const history = (id: string) =>
    namespace === "conversations" ? base(id) : `${base(id)}/chat`;
  /**
   * Строит путь к ресурсу вложения.
   *
   * @param id — Идентификатор переписки.
   * @param attachmentId — Идентификатор файла в чате.
   */
  const attachmentPath = (id: string, attachmentId: string) =>
    `${base(id)}/attachments/${encodeURIComponent(attachmentId)}`;
  /**
   * Получает данные для скачивания вложения.
   *
   * @param id — Идентификатор переписки.
   * @param attachmentId — Идентификатор файла в чате.
   * @param signal — Сигнал отмены операции.
   */
  const attachmentDownload = (
    id: string,
    attachmentId: string,
    signal?: AbortSignal,
  ) =>
    request<{ url: string; expiresAt: string; authenticated?: boolean }>(
      `${attachmentPath(id, attachmentId)}/download`,
      { signal },
    );
  /**
   * Загружает файл с учётом способа авторизации.
   *
   * @param id — Идентификатор переписки.
   * @param file — Метаданные вложения.
   * @param authenticated — Требуется ли авторизация при скачивании.
   * @param signal — Сигнал отмены операции.
   */
  const attachmentBlob = async (
    id: string,
    file: Pick<AttachmentPreview, "id" | "size" | "mimeType">,
    authenticated: boolean,
    signal?: AbortSignal,
  ): Promise<Blob> => {
    const version = identityVersion;
    let response: Response;
    if (authenticated) {
      response = await binaryRequest(`${attachmentPath(id, file.id)}/content`, {
        signal,
      });
    } else {
      const { url, authenticated } = await attachmentDownload(
        id,
        file.id,
        signal,
      );
      const target = new URL(url, window.location.origin);
      if (
        authenticated ||
        target.origin !== window.location.origin ||
        !["http:", "https:"].includes(target.protocol) ||
        target.username ||
        target.password
      )
        throw new Error("Preview storage must be on the application origin");
      response = await fetch(target, {
        credentials: "omit",
        redirect: "error",
        signal,
      });
      if (!response.ok) {
        await response.body?.cancel();
        throw new ApiError(response.status, "Файл недоступен.");
      }
    }
    return readPrivateBlob(response, signal, file.size, version, file.mimeType);
  };
  /**
   * Скачивает зашифрованные байты вложения.
   *
   * @param id — Идентификатор переписки.
   * @param file — Метаданные вложения.
   * @param signal — Сигнал отмены операции.
   */
  const encryptedAttachment = async (
    id: string,
    file: AttachmentPreview,
    signal?: AbortSignal,
  ): Promise<Blob> => {
    const meta = file.encryptedFile;
    if (
      namespace !== "conversations" ||
      !meta ||
      file.status !== "attached" ||
      file.id !== meta.id ||
      file.size !== meta.size ||
      file.mimeType !== meta.mimeType
    )
      throw new ApiError(422, "Не удалось проверить зашифрованное вложение.");
    checkEncryptedMetadata(meta);
    const version = identityVersion;
    const ciphertext = await attachmentBlob(
      id,
      { id: file.id, ...opaqueAttachment(meta.size) },
      true,
      signal,
    );
    const result = await decryptAttachment(id, meta, ciphertext, signal);
    if (version !== identityVersion)
      throw new DOMException("Account changed", "AbortError");
    return result;
  };
  return {
    /**
     * Ищет сообщения по тексту до указанной позиции.
     *
     * @param id — Идентификатор переписки.
     * @param q — Текст поискового запроса.
     * @param before — Курсор для загрузки более ранних элементов.
     * @param signal — Сигнал отмены операции.
     */
    searchMessages: (
      id: string,
      q: string,
      before?: string,
      signal?: AbortSignal,
    ) =>
      request<ChatPage>(
        `${history(id)}/messages/search?${new URLSearchParams({ q, limit: "20", ...(before ? { before } : {}) })}`,
        { signal },
      ),
    /**
     * Загружает соседние сообщения для перехода к результату поиска.
     *
     * @param id — Идентификатор переписки.
     * @param messageId — Идентификатор сообщения.
     * @param signal — Сигнал отмены операции.
     */
    messageContext: (id: string, messageId: string, signal?: AbortSignal) =>
      request<ChatPage>(
        `${history(id)}/messages/${encodeURIComponent(messageId)}/context`,
        { signal },
      ),
    /**
     * Запрашивает страницу истории чата.
     *
     * @param id — Идентификатор переписки.
     * @param before — Курсор для загрузки более ранних элементов.
     * @param signal — Сигнал отмены операции.
     */
    messages: (id: string, before?: string, signal?: AbortSignal) =>
      request<ChatPage>(
        `${base(id)}/messages?limit=50${before ? `&before=${encodeURIComponent(before)}` : ""}`,
        { signal },
      ),
    /**
     * Публикует сообщение в чате.
     *
     * @param id — Идентификатор переписки.
     * @param body — Текст, вложения и параметры отправки сообщения.
     */
    sendMessage: (
      id: string,
      body: {
        clientRequestId: string;
        text: string;
        replyTo?: string;
        attachmentIds?: string[];
      },
    ) =>
      request<Item<ChatMessage>>(`${base(id)}/messages`, {
        method: "POST",
        body,
      }),
    /**
     * Отправляет новую редакцию сообщения.
     *
     * @param id — Идентификатор переписки.
     * @param messageId — Идентификатор сообщения.
     * @param text — Исходный текст.
     */
    editMessage: (id: string, messageId: string, text: string) =>
      request<Item<ChatMessage>>(
        `${base(id)}/messages/${encodeURIComponent(messageId)}`,
        { method: "PATCH", body: { text } },
      ),
    /**
     * Удаляет сообщение из переписки.
     *
     * @param id — Идентификатор переписки.
     * @param messageId — Идентификатор сообщения.
     * @param signal — Сигнал отмены операции.
     */
    deleteMessage: (id: string, messageId: string, signal?: AbortSignal) =>
      request<Item<ChatMessage>>(
        `${base(id)}/messages/${encodeURIComponent(messageId)}`,
        { method: "DELETE", signal },
      ),
    /**
     * Передаёт реакцию на сообщение.
     *
     * @param id — Идентификатор переписки.
     * @param messageId — Идентификатор сообщения.
     * @param emoji — Выбранный эмодзи.
     */
    reactToMessage: (
      id: string,
      messageId: string,
      emoji: MessageReactionEmoji | null,
    ) =>
      request<Items<MessageReaction>>(
        `${base(id)}/messages/${encodeURIComponent(messageId)}/reaction`,
        { method: "PUT", body: { emoji } },
      ),
    /**
     * Получает текущую отметку прочтения.
     *
     * @param id — Идентификатор переписки.
     * @param signal — Сигнал отмены операции.
     */
    chatRead: (id: string, signal?: AbortSignal) =>
      request<Item<ChatReadState>>(`${base(id)}/chat/read`, { signal }),
    /**
     * Подтверждает чтение до выбранного сообщения.
     *
     * @param id — Идентификатор переписки.
     * @param messageId — Идентификатор сообщения.
     */
    markChatRead: (id: string, messageId: string) =>
      request<Item<ChatReadState>>(
        namespace === "conversations"
          ? `${base(id)}/read`
          : `${base(id)}/chat/read`,
        {
          method: namespace === "conversations" ? "POST" : "PUT",
          body: { messageId },
        },
      ),
    /**
     * Запрашивает параметры загрузки нового вложения.
     *
     * @param id — Идентификатор переписки.
     * @param body — Описание файла перед загрузкой.
     */
    initAttachment: (
      id: string,
      body: {
        clientRequestId: string;
        filename: string;
        mimeType: string;
        size: number;
      },
    ) =>
      request<Item<ChatAttachment> & { uploadUrl: string }>(
        `${base(id)}/attachments/init`,
        { method: "POST", body },
      ),
    /**
     * Подтверждает завершение загрузки файла.
     *
     * @param id — Идентификатор переписки.
     * @param attachmentId — Идентификатор файла в чате.
     */
    finalizeAttachment: (id: string, attachmentId: string) =>
      request<Item<ChatAttachment>>(
        `${base(id)}/attachments/${encodeURIComponent(attachmentId)}/finalize`,
        { method: "POST", body: {} },
      ),
    attachmentDownload,
    encryptedAttachment,
    /**
     * Получает предварительный просмотр вложения.
     *
     * @param id — Идентификатор переписки.
     * @param file — Метаданные вложения.
     * @param authenticated — Требуется ли авторизация при скачивании.
     * @param signal — Сигнал отмены операции.
     */
    attachmentPreview: async (
      id: string,
      file: AttachmentPreview,
      authenticated: boolean,
      signal: AbortSignal,
    ) => {
      if (!canPreviewChatAttachment(file))
        throw new ApiError(422, "Предпросмотр этого файла недоступен.");
      return file.encryptedFile
        ? encryptedAttachment(id, file, signal)
        : attachmentBlob(id, file, authenticated, signal);
    },
    /**
     * Запрашивает содержимое файла с авторизацией.
     *
     * @param id — Идентификатор переписки.
     * @param attachmentId — Идентификатор файла в чате.
     * @param signal — Сигнал отмены операции.
     */
    attachmentContent: (
      id: string,
      attachmentId: string,
      signal?: AbortSignal,
    ) =>
      privateBlob(
        `${attachmentPath(id, attachmentId)}/content`,
        signal,
        100 * 1024 * 1024,
      ),
  };
}
export type ChatTransport = ReturnType<typeof createChatAPI>;
export const personalChatAPI = createChatAPI("conversations");

// Never fall back to plaintext after seeing a protected conversation on this device.
const encryptedChats = new Set<string>();
/**
 * Запоминает или проверяет включение шифрования в переписке.
 *
 * @param id — Идентификатор переписки.
 * @param enabled — Отметить переписку как защищённую.
 */
export function chatIsProtected(id: string, enabled = false) {
  const key = "meetspace:e2ee:v1:" + id;
  if (enabled && !encryptedChats.has(id)) {
    encryptedChats.add(id);
    try {
      localStorage.setItem(key, "1");
    } catch {
      /* still pinned in memory */
    }
  }
  if (encryptedChats.has(id)) return true;
  try {
    return localStorage.getItem(key) === "1";
  } catch {
    return false;
  }
}

// A second browser may have enabled E2EE since the composer opened.
/**
 * Запрещает передачу открытого текста в защищённый чат.
 *
 * @param id — Идентификатор переписки.
 * @param signal — Сигнал отмены операции.
 */
export async function assertPlainChat(id: string, signal?: AbortSignal) {
  if (
    chatIsProtected(id) ||
    chatIsProtected(
      id,
      (await api.personalConversation(id, signal)).item.e2eeEnabled,
    )
  )
    throw new ApiError(
      409,
      "В чате включено сквозное шифрование. Обновите чат.",
    );
}
