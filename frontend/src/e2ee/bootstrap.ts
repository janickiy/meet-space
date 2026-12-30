import { defaultLabel } from "./runtime.ts";
import type { QueryClient } from "@tanstack/react-query";
import { ApiError } from "../api";
import {
  associateLogin,
  certText,
  devices,
  forgetDevice,
  newRecoveryKey,
  register,
  replenish,
  verify,
  type DeviceList,
  type LocalDevice,
} from "./devices";
import { withVault } from "./vault";

type Bootstrap = { rootKey: string; code: string };
export type DeviceState = "connected" | "pair" | "error";

export { defaultLabel };

// The first root must survive both a crash before POST and a lost response after it.
// An existing server identity always requires a device certificate or explicit recovery.
/**
 * Сопоставляет локальное устройство с реестром и оформляет первое подключение.
 *
 * @param userId — Идентификатор пользователя.
 * @param signal — Сигнал отмены операции.
 */
export async function ensureDevice(userId: string, signal?: AbortSignal) {
  if (!navigator.locks || !globalThis.isSecureContext || !globalThis.indexedDB)
    throw new Error(
      "Для шифрования нужен современный браузер с HTTPS и локальным хранилищем.",
    );
  return navigator.locks.request(
    "meetspace-enrol/" + userId,
    { signal },
    async () => {
      let list = await devices(signal);
      if (
        typeof list.rootKey !== "string" ||
        !Array.isArray(list.devices) ||
        list.devices.some((d) => d.userId !== userId) ||
        (!list.rootKey && list.devices.length)
      )
        throw new Error("Не удалось проверить устройства этого аккаунта.");
      const { local, pending, first } = await withVault(
        userId,
        async (vault) => {
          signal?.throwIfAborted();
          const local = await vault.get<LocalDevice>("device");
          const pin = await vault.get<string>("pin/" + userId);
          if (
            (pin && pin !== list.rootKey) ||
            (local && local.rootKey !== list.rootKey)
          )
            throw new Error(
              "Ключ аккаунта изменился. Подключение остановлено.",
            );
          let first = await vault.get<Bootstrap>("bootstrap");
          let pending = await vault.get<LocalDevice>("pending");
          if (!list.rootKey && !first) {
            first = await newRecoveryKey();
            await vault.save({ bootstrap: first });
          } else if (list.rootKey && first && first.rootKey !== list.rootKey) {
            // A different browser enrolled first. Its key may never be replaced.
            await vault.save({}, [
              "bootstrap",
              "pending",
              "pendingAuthority",
              "pendingBatch",
              ...(await vault.list("kp/")),
            ]);
            pending = undefined;
            first = undefined;
          }
          return { local, pending, first };
        },
      );
      if (local) {
        if (
          list.loginChallenge &&
          list.devices.some(
            (d) =>
              d.deviceId === local.deviceId &&
              d.publicKey === local.publicKey &&
              !d.revokedAt,
          )
        )
          list =
            (await associateLogin(local, list.loginChallenge, signal)) ?? list;
        const match = list.devices.find((d) => d.deviceId === local.deviceId);
        if (!match || match.publicKey !== local.publicKey)
          throw new Error("Не удалось подтвердить это устройство.");
        await verify(list.rootKey, certText(local), match.certificate);
        if (!match.revokedAt) return { list, connected: match };
        await forgetDevice(userId, local.deviceId);
        return { list, connected: undefined };
      }
      const accepted =
        pending &&
        list.devices.find(
          (d) =>
            d.deviceId === pending.deviceId &&
            d.publicKey === pending.publicKey,
        );
      if (accepted?.revokedAt) {
        await withVault(userId, async (vault) => {
          if (
            (await vault.get<LocalDevice>("pending"))?.deviceId ===
            accepted.deviceId
          )
            await vault.save({}, [
              "pending",
              "pendingAuthority",
              "pendingBatch",
              "bootstrap",
              ...(await vault.list("kp/")),
            ]);
        });
        return { list, connected: undefined };
      }
      const link = await withVault(userId, (vault) =>
        vault.get<{ deviceId: string; source: string; certificate: string }>(
          "pendingLink",
        ),
      );
      const linked =
        link &&
        link.deviceId === pending?.deviceId &&
        list.devices.some((d) => d.deviceId === link.source && !d.revokedAt);
      if (!first && !accepted && !linked) return { list, connected: undefined };
      try {
        const id = await register(
          userId,
          first?.rootKey || list.rootKey,
          defaultLabel(),
          first?.code || "",
          first
            ? undefined
            : (accepted?.certificate ??
                (linked ? link.certificate : undefined)),
          signal,
        );
        const refreshed: DeviceList = await devices(signal);
        const connected = refreshed.devices.find(
          (d) => d.userId === userId && d.deviceId === id && !d.revokedAt,
        );
        if (!connected) throw new Error("Обновите список устройств.");
        return { list: refreshed, connected };
      } catch (e) {
        if (e instanceof ApiError && e.status === 409 && first) {
          const updated = await devices(signal);
          if (updated.rootKey && updated.rootKey !== first.rootKey)
            return { list: updated, connected: undefined };
        }
        throw e;
      }
    },
  );
}

/**
 * Обновляет состояние шифрования после изменения устройства.
 *
 * @param client — Клиент кэша запросов текущей сессии.
 * @param userId — Идентификатор пользователя.
 * @param state — Новое состояние подключения устройства.
 */
export async function deviceChanged(
  client: QueryClient,
  userId: string,
  state: DeviceState,
) {
  client.setQueryData(["e2ee-state", userId], state);
  await Promise.all(
    [
      "personal-list",
      "personal-detail",
      "personal-chat",
      "personal-chat-pins",
      "personal-chat-search",
      "personal-materials",
    ].map((key) => client.invalidateQueries({ queryKey: [key] })),
  );
}

// Only public status is cached in React Query. Credentials stay in the local vault.
/**
 * Запускает фоновое обслуживание устройства до отмены.
 *
 * @param client — Клиент кэша запросов текущей сессии.
 * @param userId — Идентификатор пользователя.
 * @param signal — Сигнал отмены операции.
 */
export function maintainDevices(
  client: QueryClient,
  userId: string,
  signal: AbortSignal,
) {
  // Pages may open long after login and before the next maintenance tick.
  client.setQueryDefaults(["e2ee-state"], { gcTime: Infinity });
  let busy = false;
  let nextCheck = 0;
  let ready = false;
  /** Проверяет устройство, ожидающие передачи истории и резервное копирование. */
  async function check() {
    if (signal.aborted || busy) return;
    busy = true;
    try {
      if (Date.now() >= nextCheck) {
        const { list, connected } = await ensureDevice(userId, signal);
        if (signal.aborted) return;
        ready = !!connected;
        const state = connected ? "connected" : "pair";
        if (client.getQueryData(["e2ee-state", userId]) !== state) {
          await deviceChanged(client, userId, state);
          if (!signal.aborted)
            void client.invalidateQueries({
              queryKey: ["e2ee-settings", userId],
            });
        }
        nextCheck = Date.now() + (connected ? 600_000 : 60_000);
        if (connected && (connected.remaining ?? 0) < 12)
          await replenish(userId, signal, list).catch(() => {
            nextCheck = 0;
          });
      }
      if (ready && !signal.aborted) {
        const status = ["e2ee-transfer", userId];
        if (await withVault(userId, (v) => v.get("transfer"))) {
          client.setQueryData(status, "Синхронизация истории…");
          try {
            const { receiveHistory } = await import("./historyTransfer");
            const count = await receiveHistory(userId, signal);
            if (signal.aborted) return;
            client.setQueryData(
              status,
              "История синхронизирована. Добавлено сообщений — " + (count ?? 0),
            );
            await deviceChanged(client, userId, "connected");
          } catch (error) {
            if (signal.aborted) return;
            if (error instanceof ApiError && error.status === 404) {
              await withVault(userId, (v) => v.save({}, ["transfer"]));
              client.setQueryData(
                status,
                "Копия истории для переноса больше недоступна.",
              );
            } else
              client.setQueryData(
                status,
                "Перенос истории прерван. Повторим при подключении к сети или через минуту.",
              );
            return;
          }
        }
        const { runAutoBackup } = await import("./autoBackup");
        await runAutoBackup(userId, signal).catch(() => {
          /* A failed background backup must not interrupt device synchronization. */
        });
      }
    } catch {
      ready = false;
      if (!signal.aborted) client.setQueryData(["e2ee-state", userId], "error");
    } finally {
      busy = false;
    }
  }
  /** Запрашивает внеочередную проверку устройства. */
  function refresh() {
    nextCheck = 0;
    void check();
  }
  window.addEventListener("online", refresh, { signal });
  window.addEventListener("meetspace-device-changed", refresh, { signal });
  const timer = window.setInterval(check, 60_000);
  signal.addEventListener("abort", () => clearInterval(timer), { once: true });
  void check();
}
