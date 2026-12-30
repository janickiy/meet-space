/**
 * Удаляет сообщения по порядку до первой ошибки, чтобы оставшиеся можно было удалить повторно.
 *
 * @param ids — Идентификаторы выбранных сообщений.
 * @param remove — Функция удаления одного сообщения по идентификатору.
 * @param signal — Сигнал отмены операции.
 * @param onDeleted — Обработчик каждого успешного удаления.
 */
export async function deleteChatMessages<T>(
  ids: string[],
  remove: (id: string, signal: AbortSignal) => Promise<T>,
  signal: AbortSignal,
  onDeleted: (id: string, result: T) => void,
) {
  const unique = [...new Set(ids)];
  const deleted: string[] = [];
  for (const id of unique) {
    if (signal.aborted) break;
    try {
      const result = await remove(id, signal);
      deleted.push(id);
      onDeleted(id, result);
    } catch (error) {
      return { deleted, remaining: unique.slice(deleted.length), error };
    }
  }
  return { deleted, remaining: unique.slice(deleted.length), error: null };
}
