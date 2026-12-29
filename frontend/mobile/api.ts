import { current, post } from "./runtime";
import type {
  ChatPage,
  PersonalPage,
  PersonalConversation,
  GroupMember,
  User,
} from "../src/types";

export class ApiError extends Error {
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
    const clear = () => {
      pending.delete(id);
      signal.removeEventListener("abort", abort);
      clearTimeout(timer);
    };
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
const chat = (id: string) => "/conversations/" + encodeURIComponent(id);
const page = (before?: string) =>
  "?limit=50" + (before ? "&before=" + encodeURIComponent(before) : "");
export const api = {
  me: (signal?: AbortSignal) => request<{ user: User }>("/auth/me", { signal }),
  personalConversations: (before?: string, signal?: AbortSignal) =>
    request<PersonalPage>("/conversations" + page(before), { signal }),
  personalConversation: (id: string) =>
    request<{ item: PersonalConversation }>(chat(id)),
  groupMembers: (id: string) =>
    request<{ items: GroupMember[] }>(chat(id) + "/members"),
};
export const personalChatAPI = {
  messages: (id: string, before?: string, signal?: AbortSignal) =>
    request<ChatPage>(chat(id) + "/messages" + page(before), { signal }),
};
