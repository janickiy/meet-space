import { request } from "../api";
import { sign, verify } from "./devices";

export type SyncKind = "pair" | "recovery" | "backup" | "chunk" | "transfer";
export type SyncInfo = {
  id: string;
  deviceId: string;
  revision: number;
  updatedAt: string;
};
export type SyncRecord = SyncInfo & { data: string; signature: string };

function path(kind: SyncKind, id: string) {
  if (!/^[\da-f]{8}-(?:[\da-f]{4}-){3}[\da-f]{12}$/.test(id))
    throw new Error("Некорректный идентификатор.");
  return `/e2ee/sync/${kind}/${id}`;
}
function transcript(
  userId: string,
  kind: SyncKind,
  id: string,
  deviceId: string,
  revision: number,
  data: string,
) {
  path(kind, id);
  path(kind, deviceId);
  if (
    !Number.isSafeInteger(revision) ||
    revision < 1 ||
    typeof data !== "string" ||
    /[\r\n]/.test(data)
  )
    throw new Error("Повреждены данные синхронизации.");
  return ["meetspace/sync/v1", userId, kind, id, deviceId, revision, data].join(
    "\n",
  );
}
export async function listSync(
  kind: Exclude<SyncKind, "pair" | "transfer">,
  signal?: AbortSignal,
) {
  const { items } = await request<{ items: SyncInfo[] }>(`/e2ee/sync/${kind}`, {
    signal,
  });
  return items ?? [];
}
export async function getSync(
  kind: SyncKind,
  id: string,
  signal?: AbortSignal,
): Promise<SyncRecord> {
  const item = await request<SyncRecord>(path(kind, id), { signal });
  if (item.id !== id) throw new Error("Подмена данных синхронизации.");
  return item;
}
export async function verifySync(
  userId: string,
  kind: SyncKind,
  record: SyncRecord,
  publicKey: string,
) {
  await verify(
    publicKey,
    transcript(
      userId,
      kind,
      record.id,
      record.deviceId,
      record.revision,
      record.data,
    ),
    record.signature,
  );
}
export async function putSync(
  userId: string,
  kind: SyncKind,
  id: string,
  deviceId: string,
  signKey: string,
  revision: number,
  data: string,
  signal?: AbortSignal,
): Promise<void> {
  const signature = await sign(
    signKey,
    transcript(userId, kind, id, deviceId, revision, data),
  );
  await request(path(kind, id), {
    method: "PUT",
    body: { deviceId, signature, revision, data },
    signal,
  });
}
export async function deleteSync(
  userId: string,
  kind: SyncKind,
  info: SyncInfo,
  deviceId: string,
  signKey: string,
  signal?: AbortSignal,
) {
  const { id, revision } = info;
  const signature = await sign(
    signKey,
    transcript(userId, kind, id, deviceId, revision, ""),
  );
  await request(path(kind, id), {
    method: "DELETE",
    body: { deviceId, signature, revision },
    signal,
  });
}
