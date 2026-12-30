import { current, post } from "./runtime";
import type {
  ChatPage,
  PersonalPage,
  PersonalConversation,
  GroupMember,
  User,
} from "../src/types";

export class ApiError extends Error {
  /**
   * Создаёт ошибку API с кодом ответа и пояснением для пользователя.
   *
   * @param status — HTTP-статус.
   * @param message — пояснение ошибки.
   */
  constructor(
    public status: number,
    message: string,
  ) {
    super(message);
  }
}
type Response = {
  type: "response";
  id: string;
  status: number;
  body?: unknown;
};
const pending = new Map<string, (r: Response) => void>();
/**
 * Передаёт ответ из нативного приложения ожидающему обработчику по идентификатору
 * запроса.
 *
 * @param r — ответ с идентификатором, статусом и необязательным телом.
 */
export function answer(r: Response) {
  pending.get(r.id)?.(r);
}

type Options = {
  body?: unknown;
  signal?: AbortSignal;
  public?: boolean;
  method?: string;
  sessionCookie?: boolean;
};
/**
 * Выбирает понятное пользователю описание ошибки HTTP.
 *
 * @param status — код ответа сервера.
 */
const failure = (status: number) =>
  status === 401
    ? "Войдите в аккаунт заново."
    : status === 403
      ? "Сервер отклонил запрос. Проверьте права и устройство."
      : status === 409
        ? "Данные изменились. Обновите список устройств и повторите."
        : status === 429
          ? "Слишком много попыток. Подождите немного."
          : status === 404 || status === 410
            ? "Запрос недоступен или срок действия кода истёк."
            : "Не удалось связаться с сервером шифрования.";

/**
 * Выполняет HTTP-запрос через нативное приложение от имени текущего вызова.
 *
 * @param path — относительный путь API.
 * @param options — метод, данные, режим доступа и параметры отмены.
 */
export function request<T>(path: string, options: Options = {}): Promise<T> {
  const { origin, userId, id: callId, signal } = current();
  const method = options.method ?? "GET";
  const isPublic = options.public === true;
  // Only the three explicitly public QR exchanges can run before sign-in.
  if (
    isPublic !== /^\/auth\/qr\/(start|preview|finish)$/.test(path) ||
    (!isPublic && !userId) ||
    (isPublic && userId) ||
    !/^\/(?:auth\/(?:qr\/(?:start|preview|finish|approve|request)|me)$|e2ee\/|conversations(?:[/?]|$))/.test(
      path,
    ) ||
    /[\\#\s]|(?:^|\/)\.{1,2}(?:\/|$)|%2f|%5c/i.test(path.split("?")[0]) ||
    new URL(path, origin).origin !== origin
  )
    throw new Error("Недопустимый адрес запроса.");
  signal.throwIfAborted();
  options.signal?.throwIfAborted();
  return new Promise<T>((resolve, reject) => {
    const id = crypto.randomUUID();
    /** Удаляет ожидающий запрос, его таймер и обработчик отмены. */
    const clear = () => {
      pending.delete(id);
      signal.removeEventListener("abort", abort);
      clearTimeout(timer);
    };
    /** Прерывает ожидание ответа с причиной отмены текущего вызова. */
    const abort = () => {
      clear();
      reject(signal.reason);
    };
    const timer = setTimeout(() => {
      clear();
      reject(new ApiError(0, failure(0)));
    }, 60000);
    signal.addEventListener("abort", abort, { once: true });
    pending.set(id, (r) => {
      clear();
      if (Number.isInteger(r.status) && r.status >= 200 && r.status < 300)
        resolve(r.body as T);
      else reject(new ApiError(r.status, failure(r.status)));
    });
    try {
      post({
        type: "http",
        id,
        callId,
        origin,
        userId,
        path,
        method,
        public: isPublic,
        body: options.body,
      });
    } catch (e) {
      clear();
      reject(e);
    }
  });
}
/**
 * Формирует путь к переписке с кодированием идентификатора.
 *
 * @param id — идентификатор переписки.
 */
const chat = (id: string) => "/conversations/" + encodeURIComponent(id);
/**
 * Ограничивает выборку 50 записями и добавляет курсор предыдущей страницы.
 *
 * @param before — необязательная граница выборки.
 */
const page = (before?: string) =>
  "?limit=50" + (before ? "&before=" + encodeURIComponent(before) : "");
export const api = {
  /**
   * Запрашивает профиль текущего пользователя.
   *
   * @param signal — сигнал отмены операции.
   */
  me: (signal?: AbortSignal) => request<{ user: User }>("/auth/me", { signal }),
  /**
   * Загружает страницу личных и групповых переписок.
   *
   * @param before — курсор предыдущей страницы.
   * @param signal — сигнал отмены операции.
   */
  personalConversations: (before?: string, signal?: AbortSignal) =>
    request<PersonalPage>("/conversations" + page(before), { signal }),
  /**
   * Загружает сведения о выбранной переписке.
   *
   * @param id — идентификатор переписки.
   */
  personalConversation: (id: string) =>
    request<{ item: PersonalConversation }>(chat(id)),
  /**
   * Запрашивает список участников группы.
   *
   * @param id — идентификатор группы.
   */
  groupMembers: (id: string) =>
    request<{ items: GroupMember[] }>(chat(id) + "/members"),
};
export const personalChatAPI = {
  /**
   * Получает страницу сообщений переписки.
   *
   * @param id — идентификатор переписки.
   * @param before — курсор для более ранних сообщений.
   * @param signal — сигнал отмены операции.
   */
  messages: (id: string, before?: string, signal?: AbortSignal) =>
    request<ChatPage>(chat(id) + "/messages" + page(before), { signal }),
};
