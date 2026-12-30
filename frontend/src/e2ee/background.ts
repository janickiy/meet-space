import type { LocalDevice, Member, Prekey } from "./devices";
export type Job =
  | { kind: "packages"; local: LocalDevice }
  | {
      kind: "group";
      local: LocalDevice;
      conversation: string;
      id: string;
      keys: Map<string, string>;
      members: Member[];
    };
type Response = {
  packages: { packages: Prekey[]; secrets: Record<string, unknown> };
  group: {
    body: {
      sessionId: string;
      deviceId: string;
      welcome: string;
      recipients: { deviceId: string; packageId: string }[];
    };
    encoded: string;
  };
};

// Each job gets a short-lived worker. No account recovery key, access token or
// network requests are needed to prepare a batch or the initial MLS commit.
/**
 * Выполняет подготовку данных MLS в отдельном рабочем потоке.
 *
 * @param job — Задание для фонового потока MLS.
 */
export async function prepare<T extends Job>(
  job: T,
): Promise<Response[T["kind"]]> {
  const worker = new Worker(new URL("./mls.worker.ts", import.meta.url), {
    type: "module",
  });
  try {
    return await new Promise<Response[T["kind"]]>((resolve, reject) => {
      /**
       * Возвращает результат задачи MLS или передаёт ошибку вызывающему коду.
       *
       * @param data — Ответ рабочего потока.
       */
      worker.onmessage = ({ data }) =>
        data.error ? reject(new Error(data.error)) : resolve(data.value);
      /** Отклоняет задачу при ошибке рабочего потока или его сообщения. */
      worker.onerror = worker.onmessageerror = () =>
        reject(new Error("Браузер не смог запустить шифрование."));
      worker.postMessage(job);
    });
  } finally {
    worker.terminate();
  }
}
