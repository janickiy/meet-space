import { api, ApiError } from "./api";

// Ограничьте объем данных, передаваемых из одного UI, восемью слотами для приватного контента
// на сервере.
let active = 0;
const waiting: Array<() => void> = [];
/**
 * Ограничивает число одновременных загрузок фотографий.
 *
 * @param load — Функция загрузки данных с поддержкой отмены.
 * @param signal — Сигнал отмены операции.
 */
async function withSlot<T>(load: () => Promise<T>, signal: AbortSignal) {
  signal.throwIfAborted();
  await new Promise<void>((resolve, reject) => {
    /** Занимает освободившееся место в очереди. */
    const enter = () => {
      signal.removeEventListener("abort", cancel);
      active++;
      resolve();
    };
    /** Снимает ожидающую загрузку при отмене. */
    const cancel = () => {
      const index = waiting.indexOf(enter);
      if (index >= 0) waiting.splice(index, 1);
      reject(signal.reason);
    };
    if (active < 6) enter();
    else {
      waiting.push(enter);
      signal.addEventListener("abort", cancel, { once: true });
    }
  });
  try {
    signal.throwIfAborted();
    return await load();
  } finally {
    active--;
    waiting.shift()?.();
  }
}

/**
 * Ожидает перед повтором с поддержкой отмены.
 *
 * @param ms — Продолжительность ожидания в миллисекундах.
 * @param signal — Сигнал отмены операции.
 */
function pause(ms: number, signal: AbortSignal) {
  signal.throwIfAborted();
  return new Promise<void>((resolve, reject) => {
    /** Прерывает таймер ожидания. */
    const cancel = () => {
      clearTimeout(timer);
      reject(signal.reason);
    };
    const timer = setTimeout(() => {
      signal.removeEventListener("abort", cancel);
      resolve();
    }, ms);
    signal.addEventListener("abort", cancel, { once: true });
  });
}

/**
 * Без байтового кэша: каждый подключенный аватар имеет собственный приватный объект URL и освобождает его.
 *
 * @param id — Идентификатор группового чата.
 * @param signal — Сигнал отмены операции.
 */
export async function loadGroupAvatar(id: string, signal: AbortSignal) {
  return loadPrivateImage(() => api.groupAvatar(id, signal), signal);
}

/**
 * Загружает аватары и миниатюры вложений через общую очередь с ограничением параллелизма.
 *
 * @param load — Функция загрузки данных с поддержкой отмены.
 * @param signal — Сигнал отмены операции.
 */
export async function loadPrivateImage<T>(
  load: () => Promise<T>,
  signal: AbortSignal,
) {
  for (let attempt = 0; ; attempt++) {
    try {
      return await withSlot(load, signal);
    } catch (error) {
      if (!(error instanceof ApiError) || error.status !== 429 || attempt >= 2)
        throw error;
      await pause(500 * (attempt + 1), signal);
    }
  }
}
