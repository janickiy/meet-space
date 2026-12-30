import type { ChatMessage, ChatPage } from "../types";
import { readHistoryPage } from "./chat";

/**
 * Ищет сообщения в доступной локальной истории чата.
 *
 * @param user — Идентификатор локального пользователя.
 * @param id — Идентификатор переписки.
 * @param q — Текст поискового запроса.
 * @param before — Курсор для загрузки более ранних элементов.
 * @param signal — Сигнал отмены операции.
 */
export async function searchHistory(
  user: string,
  id: string,
  q: string,
  before: string | undefined,
  signal: AbortSignal,
): Promise<ChatPage> {
  const worker = new Worker(new URL("./search.worker.ts", import.meta.url), {
    type: "module",
  });
  const rows: ChatMessage[] = [];
  let page: ChatPage;
  let budget = 4;
  try {
    // Use only pages the server still authorizes. Never search a stale local copy
    // of a deleted message or a conversation with revoked access.
    do {
      signal.throwIfAborted();
      page = await readHistoryPage(user, id, before, signal);
      for (const row of page.items.slice().reverse()) {
        if (!row.deletedAt && !row.e2eeLocked && !row.call) rows.push(row);
      }
      before = page.nextCursor || undefined;
    } while (
      before &&
      rows.length < 200 &&
      page.items.length &&
      !signal.aborted &&
      --budget > 0
    );
    signal.throwIfAborted();
    const ids = await new Promise<string[]>((resolve, reject) => {
      /**
       * Возвращает результаты локального поиска.
       *
       * @param event — Ответ рабочего потока с найденными сообщениями.
       */
      worker.onmessage = (event) => resolve(event.data);
      /** Отклоняет запрос поиска при ошибке рабочего потока. */
      worker.onerror = () =>
        reject(new Error("Не удалось выполнить локальный поиск."));
      worker.postMessage({
        query: q,
        rows: rows.map(({ id, text }) => ({ id, text })),
      });
    });
    const found = new Set(ids);
    return { ...page, items: rows.filter((row) => found.has(row.id)) };
  } finally {
    worker.terminate();
  }
}
