import { deviceIdentity, suite } from "./protocol";
import { prepare } from "./background";
import { ApiError, request } from "../api";
import { base64, bytes, digest, utf8, withVault, type Vault } from "./vault";

export type Prekey = { id: string; data: string };
export type Device = {
  userId: string;
  deviceId: string;
  publicKey: string;
  certificate: string;
  label?: string;
  browser?: string;
  platform?: string;
  lastLoginIp?: string;
  lastLoginAt?: string;
  remaining?: number;
  revokedAt?: string | null;
  package?: Prekey;
};
export type Member = { userId: string; rootKey: string; devices: Device[] };
export type Directory = {
  enabled: boolean;
  sessionId: string | null;
  members: Member[];
};
export type LocalDevice = Pick<Device, "userId" | "deviceId" | "publicKey"> & {
  signKey: string;
  rootKey: string;
};
export type DeviceList = {
  rootKey: string;
  devices: Device[];
  loginChallenge?: string;
};

/**
 * Запрашивает устройства текущей учётной записи.
 *
 * @param signal — Сигнал отмены операции.
 */
export const devices = (signal?: AbortSignal) =>
  request<DeviceList>("/e2ee/devices", { signal });
/**
 * Загружает реестр ключей участников переписки.
 *
 * @param conversation — Идентификатор переписки.
 * @param signal — Сигнал отмены операции.
 */
export const directory = (conversation: string, signal?: AbortSignal) =>
  request<Directory>(
    `/conversations/${encodeURIComponent(conversation)}/e2ee`,
    { signal },
  );
/**
 * Формирует подписываемый текст сертификата устройства.
 *
 * @param device — Данные устройства.
 */
export const certText = (
  device: Pick<Device, "deviceId" | "userId" | "publicKey">,
) =>
  `meetspace/device/v1\n${device.userId}\n${device.deviceId}\n${device.publicKey}`;
/**
 * Подписывает текст закрытым ключом.
 *
 * @param secret — Закрытый ключ.
 * @param text — Подписываемый текст.
 */
export async function sign(secret: string, text: string) {
  return base64(
    await (await suite()).signature.sign(bytes(secret), utf8(text)),
  );
}
/**
 * Проверяет подпись текста по открытому ключу.
 *
 * @param key — Открытый ключ отправителя.
 * @param text — Исходный текст.
 * @param signature — Подпись для проверки.
 */
export async function verify(key: string, text: string, signature: string) {
  if (
    !(await (
      await suite()
    ).signature.verify(bytes(key), utf8(text), bytes(signature)))
  )
    throw new Error("Подпись устройства недействительна.");
}

// Only an unbound session supplies a challenge. Login time, client and IP
// come from the authenticated session, never from a page load or this POST.
/**
 * Привязывает подтверждение устройства к текущему входу.
 *
 * @param device — Данные устройства.
 * @param challenge — Одноразовый запрос сервера для привязки сеанса.
 * @param signal — Сигнал отмены операции.
 */
export async function associateLogin(
  device: LocalDevice,
  challenge?: string,
  signal?: AbortSignal,
) {
  if (typeof challenge !== "string" || !/^[A-Za-z0-9+/]{43}=$/.test(challenge))
    return;
  try {
    const signature = await sign(
      device.signKey,
      [
        "meetspace/device-login/v1",
        device.userId,
        device.deviceId,
        challenge,
      ].join("\n"),
    );
    const updated = await request<DeviceList>(
      "/e2ee/devices/" + encodeURIComponent(device.deviceId) + "/login",
      { method: "POST", signal, body: { signature } },
    );
    if (
      updated.rootKey === device.rootKey &&
      updated.devices.every((d) => d.userId === device.userId)
    )
      return updated;
  } catch (error) {
    // Retry transport failures on refresh, but honor revocation or account changes.
    signal?.throwIfAborted();
    if (error instanceof ApiError && [401, 403, 409].includes(error.status))
      throw error;
  }
}

/** Создаёт новый набор данных восстановления. */
export async function newRecoveryKey() {
  const pair = await (await suite()).signature.keygen();
  return { rootKey: base64(pair.publicKey), code: base64(pair.signKey) };
}

// Only an encrypted local vault or a user-controlled recovery method holds the account secret.
/**
 * Проверяет соответствие резервного кода корневому ключу.
 *
 * @param rootKey — Открытый корневой ключ аккаунта.
 * @param code — Код восстановления доступа.
 */
export async function requireRecovery(rootKey: string, code: string) {
  try {
    const challenge = crypto.randomUUID();
    await verify(rootKey, challenge, await sign(code.trim(), challenge));
  } catch {
    throw new Error("Ключ восстановления не подходит для этого аккаунта.");
  }
}

/**
 * Подготавливает набор пакетов ключей MLS для устройства.
 *
 * @param vault — Локальное хранилище аккаунта.
 * @param device — Данные устройства.
 */
async function makeBatch(vault: Vault, device: LocalDevice) {
  const { packages, secrets } = await prepare({
    kind: "packages",
    local: device,
  });
  await vault.save(secrets);
  return packages;
}

/**
 * Читает локальное устройство пользователя.
 *
 * @param userId — Идентификатор пользователя.
 */
export function currentDevice(userId: string) {
  return withVault(userId, (vault) => vault.get<LocalDevice>("device"));
}

export type Authority = { deviceId: string; rootKey: string; code: string };

/**
 * Возвращает доступные полномочия по управлению устройствами.
 *
 * @param userId — Идентификатор пользователя.
 */
export function authority(userId: string) {
  return withVault(userId, async (vault) => {
    const local = await vault.get<LocalDevice>("device");
    const saved = await vault.get<Authority>("authority");
    return saved &&
      local &&
      saved.deviceId === local.deviceId &&
      saved.rootKey === local.rootKey
      ? saved
      : undefined;
  });
}

// An existing v1 or QR-linked device needs an explicit recovery to manage other devices.
/**
 * Проверяет и сохраняет права управления в браузере.
 *
 * @param userId — Идентификатор пользователя.
 * @param rootKey — Открытый корневой ключ аккаунта.
 * @param code — Код восстановления доступа.
 * @param signal — Сигнал отмены операции.
 */
export async function rememberAuthority(
  userId: string,
  rootKey: string,
  code: string,
  signal?: AbortSignal,
) {
  await requireRecovery(rootKey, code);
  await withVault(userId, async (vault) => {
    const local = await vault.get<LocalDevice>("device");
    const list = await devices(signal);
    if (
      !local ||
      list.rootKey !== rootKey ||
      local.rootKey !== rootKey ||
      !list.devices.some(
        (d) =>
          d.userId === userId &&
          !d.revokedAt &&
          d.deviceId === local.deviceId &&
          d.publicKey === local.publicKey,
      )
    )
      throw new Error("Сначала подключите этот браузер.");
    await vault.save({
      authority: { deviceId: local.deviceId, rootKey, code: code.trim() },
    });
  });
}

/**
 * Подготавливает устройство, ожидающее подтверждения.
 *
 * @param userId — Идентификатор пользователя.
 * @param rootKey — Открытый корневой ключ аккаунта.
 */
export async function pendingDevice(userId: string, rootKey: string) {
  return withVault(userId, async (vault) => {
    const pending = await vault.get<LocalDevice>("pending");
    if (pending?.rootKey === rootKey) return pending;
    const pair = await (await suite()).signature.keygen();
    const device = {
      userId,
      deviceId: crypto.randomUUID(),
      rootKey,
      publicKey: base64(pair.publicKey),
      signKey: base64(pair.signKey),
    };
    await vault.save({ pending: device });
    return device;
  });
}

// Transfer only public information between browsers. A certificate can authorize
// exactly the pending device named in the transfer request.
/**
 * Создаёт запрос на подтверждение устройства.
 *
 * @param d — Данные устройства и его ключей.
 */
export const pairingRequest = (d: LocalDevice) =>
  d.deviceId + "." + d.publicKey;

/**
 * Выпускает сертификат для проверенного запроса.
 *
 * @param userId — Идентификатор пользователя.
 * @param code — Резервный код восстановления доступа.
 * @param pairing — Запрос привязки нового устройства.
 */
export async function approveDevice(
  userId: string,
  code: string,
  pairing: string,
) {
  const local = await currentDevice(userId);
  const list = await devices();
  if (
    !local ||
    !list.devices.some((d) => d.deviceId === local.deviceId && !d.revokedAt)
  )
    throw new Error("Нужно подтверждённое устройство.");
  const [deviceId, publicKey, extra] = pairing.trim().split(".");
  if (
    !/^[a-f0-9-]{36}$/.test(deviceId) ||
    !publicKey ||
    bytes(publicKey).length !== 32 ||
    extra !== undefined
  )
    throw new Error("Проверьте код нового устройства.");
  await requireRecovery(local.rootKey, code);
  return sign(code.trim(), certText({ userId, deviceId, publicKey }));
}

/**
 * Регистрирует устройство с резервным ключом или выданным сертификатом.
 *
 * @param userId — Идентификатор пользователя.
 * @param rootKey — Открытый корневой ключ аккаунта.
 * @param label — Отображаемое название устройства.
 * @param code — Резервный код восстановления доступа.
 * @param certificate — Сертификат подключаемого устройства.
 * @param signal — Сигнал отмены операции.
 */
export async function register(
  userId: string,
  rootKey: string,
  label: string,
  code: string,
  certificate?: string,
  signal?: AbortSignal,
) {
  signal?.throwIfAborted();
  const pending = await pendingDevice(userId, rootKey);
  if (!certificate) await requireRecovery(rootKey, code);
  const signed =
    certificate?.trim() || (await sign(code.trim(), certText(pending)));
  await verify(rootKey, certText(pending), signed);
  const challenge = await withVault(userId, async (vault) => {
    const pin = await vault.get<string>("pin/" + userId);
    if (pin && pin !== rootKey) throw new Error("Ключ аккаунта изменился.");
    const device = await vault.get<LocalDevice>("pending");
    if (device?.deviceId !== pending.deviceId)
      throw new Error("Устройство уже изменилось.");
    const list = await devices(signal);
    if (
      list.devices.some((d) => d.userId !== userId) ||
      (list.rootKey && list.rootKey !== rootKey)
    )
      throw new Error("Ключ аккаунта изменился.");
    const current = await vault.get<LocalDevice>("device");
    if (
      current &&
      list.devices.some((d) => d.deviceId === current.deviceId && !d.revokedAt)
    )
      throw new Error("Устройство уже подключено.");
    const existing = list.devices.find((d) => d.deviceId === device.deviceId);
    if (
      existing &&
      (existing.publicKey !== device.publicKey || existing.revokedAt)
    )
      throw new Error("Устройство отозвано.");
    if (!existing) {
      // Retries after an unavailable API must not generate unbounded unused KeyPackages.
      const batch = await vault.get<{ deviceId: string; packages: Prekey[] }>(
        "pendingBatch",
      );
      const packages =
        batch?.deviceId === device.deviceId
          ? batch.packages
          : await makeBatch(vault, device);
      if (batch?.deviceId !== device.deviceId)
        await vault.save({
          pendingBatch: { deviceId: device.deviceId, packages },
        });
      if (!certificate)
        await vault.save({
          pendingAuthority: {
            rootKey,
            code: code.trim(),
            deviceId: device.deviceId,
          },
        });
      await request("/e2ee/devices", {
        signal,
        method: "POST",
        body: {
          rootKey,
          deviceId: device.deviceId,
          label: label.trim(),
          publicKey: device.publicKey,
          certificate: signed,
          packages,
        },
      });
    }
    const first = await vault.get<{ rootKey: string }>("bootstrap");
    const saved = await vault.get<Authority>("pendingAuthority");
    const management = !certificate
      ? { rootKey, code: code.trim(), deviceId: device.deviceId }
      : saved?.rootKey === rootKey && saved.deviceId === device.deviceId
        ? saved
        : undefined;
    await vault.save(
      {
        device,
        ["pin/" + userId]: rootKey,
        remindRecovery: !!management && first?.rootKey === rootKey,
        ...(management ? { authority: management } : {}),
      },
      [
        "pending",
        "pendingLink",
        "pendingBatch",
        "bootstrap",
        "pendingAuthority",
        "autoBackup",
        ...(!management ? ["authority"] : []),
      ],
    );
    return list.loginChallenge;
  });
  await associateLogin(pending, challenge, signal);
  return pending.deviceId;
}

/**
 * Пополняет запас пакетов ключей текущего устройства.
 *
 * @param userId — Идентификатор пользователя.
 * @param signal — Сигнал отмены операции.
 * @param known — Уже загруженный реестр устройств.
 */
export async function replenish(
  userId: string,
  signal?: AbortSignal,
  known?: DeviceList,
) {
  return withVault(userId, async (vault) => {
    const device = await vault.get<LocalDevice>("device");
    if (!device) return;
    const list = known ?? (await devices(signal));
    const active = list.devices.find(
      (d) => d.deviceId === device.deviceId && !d.revokedAt,
    );
    if (
      !active ||
      (active.remaining ?? 0) >= 12 ||
      list.rootKey !== device.rootKey
    )
      return;
    const packages = await makeBatch(vault, device);
    const data = packages.map((p) => p.id + ":" + p.data).join("\n");
    const signature = await sign(
      device.signKey,
      `meetspace/packages/v1\n${userId}\n${device.deviceId}\n${data}`,
    );
    await request("/e2ee/devices/" + device.deviceId + "/packages", {
      method: "POST",
      body: { packages, signature },
      signal,
    });
  });
}

/**
 * Подписывает отзыв доступа указанного устройства.
 *
 * @param userId — Идентификатор пользователя.
 * @param rootKey — Открытый корневой ключ аккаунта.
 * @param code — Резервный код восстановления доступа.
 * @param deviceId — Идентификатор устройства.
 */
export async function revoke(
  userId: string,
  rootKey: string,
  code: string,
  deviceId: string,
) {
  await requireRecovery(rootKey, code);
  const signature = await sign(
    code.trim(),
    `meetspace/revoke/v1\n${userId}\n${deviceId}`,
  );
  await request("/e2ee/devices/" + encodeURIComponent(deviceId) + "/revoke", {
    method: "POST",
    body: { signature },
  });
  await forgetDevice(userId, deviceId);
}

/**
 * Удаляет локальные данные отключённого устройства.
 *
 * @param userId — Идентификатор пользователя.
 * @param deviceId — Идентификатор устройства.
 */
export async function forgetDevice(userId: string, deviceId: string) {
  await withVault(userId, async (vault) => {
    if ((await vault.get<LocalDevice>("device"))?.deviceId === deviceId) {
      await vault.save({}, [
        "device",
        "authority",
        "autoBackup",
        "remindRecovery",
        "pendingLink",
        "transfer",
        "recording/" + deviceId,
        "pendingBatch",
        "pending",
        "pendingAuthority",
        "bootstrap",
        ...(await vault.list("kp/")),
        ...(await vault.list("session/")),
      ]);
    }
  });
}

/**
 * Скрывает напоминание о настройке восстановления.
 *
 * @param userId — Идентификатор пользователя.
 */
export async function dismissRecoveryReminder(userId: string) {
  return withVault(userId, (vault) => vault.save({}, ["remindRecovery"]));
}
/**
 * Проверяет, нужно ли напомнить о восстановлении.
 *
 * @param userId — Идентификатор пользователя.
 */
export function recoveryReminder(userId: string) {
  return withVault(
    userId,
    async (vault) => !!(await vault.get<boolean>("remindRecovery")),
  );
}

/**
 * Форматирует отпечаток открытого ключа для ручной сверки.
 *
 * @param publicKey — Открытый ключ для проверки.
 */
export async function fingerprint(publicKey: string) {
  const hash = await digest("meetspace/root/v1\n" + publicKey);
  return Array.from(bytes(hash).slice(0, 20), (b) =>
    b.toString(16).padStart(2, "0"),
  )
    .join("")
    .match(/.{4}/g)!
    .join(" ");
}

/**
 * Проверяет ключи участников и их связь с доверенными устройствами.
 *
 * @param vault — Локальное хранилище аккаунта.
 * @param members — Проверенный состав участников.
 * @param local — Данные локального устройства.
 */
export async function checkMembers(
  vault: Vault,
  members: Member[],
  local: LocalDevice,
) {
  const pins: Record<string, string> = {};
  const keys = new Map<string, string>();
  const roots = new Map<string, string>();
  for (const member of members) {
    if (!member.rootKey || !member.devices?.length)
      throw new Error(
        "Каждому участнику нужно подключить хотя бы одно устройство.",
      );
    if (roots.has(member.userId))
      throw new Error("Повтор участника в списке устройств.");
    roots.set(member.userId, member.rootKey);
    const name = "pin/" + member.userId;
    const pinned = await vault.get<string>(name);
    if (pinned && pinned !== member.rootKey)
      throw new Error("Изменился ключ участника. Передача остановлена.");
    if (!pinned) pins[name] = member.rootKey;
    for (const device of member.devices) {
      const id = deviceIdentity(device);
      if (device.userId !== member.userId || keys.has(id) || device.revokedAt)
        throw new Error("Некорректный состав устройств.");
      await verify(member.rootKey, certText(device), device.certificate);
      keys.set(id, device.publicKey);
    }
  }
  if (
    keys.get(deviceIdentity(local)) !== local.publicKey ||
    roots.get(local.userId) !== local.rootKey
  )
    throw new Error("Устройство не входит в список получателей.");
  await vault.save(pins);
  return keys;
}
