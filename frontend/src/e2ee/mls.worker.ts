import type { Job } from "./background";
import { executeJob } from "./mlsJobs";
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
