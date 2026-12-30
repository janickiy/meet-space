import type { Job } from "./background";
import { executeJob } from "./mlsJobs";
/**
 * Выполняет фоновое задание MLS и отправляет результат клиенту.
 *
 * @param data — Задание и параметры его выполнения.
 */
self.onmessage = async ({ data }: { data: Job }) => {
  try {
    self.postMessage({
      value: await executeJob(data),
    });
  } catch (error) {
    self.postMessage({
      error:
        error instanceof Error
          ? error.message
          : "Не удалось подготовить ключи.",
    });
  }
};
