import { serverOrigin } from "./runtime.ts";
import { api, ApiError, request } from "../api";
import type { LoginResponse } from "../types";
import { defaultLabel } from "./bootstrap";
import {
  approveDevice,
  certText,
  currentDevice,
  sign,
  verify,
} from "./devices";
import {
  checkSender,
  checkTime,
  fingerprint,
  hpke,
  validLabel,
  uuid,
} from "./pairingProtocol";
import { suite } from "./protocol";
import { sendHistory, type Transfer } from "./historyTransfer";
import { base64, bytes, digest, string, utf8, withVault } from "./vault";

type Offer = {
  deviceId: string;
  ephemeral: string;
  expires: number;
  label: string;
  invitation: string;
};
type Challenge = {
  id: string;
  publicKey: string;
  offer: string;
  nonce: string;
};
type Pair = {
  deviceId: string;
  data: string;
  signature: string;
  rootSignature: string;
};
type Preview = { userId: string; pair: Pair };
type Payload = {
  rootKey: string;
  publicKey: string;
  senderCertificate: string;
  certificate: string;
  email: string;
  transfer?: Transfer;
};
const info = utf8("meetspace/qr-pair/v1").buffer;
/** Возвращает ошибку проверки запроса входа. */
const invalid = () =>
  new Error("Проверьте код, срок действия и адрес сервера MeetSpace.");
/**
 * Кодирует значение для включения в ссылку входа.
 *
 * @param value — Данные для включения в ссылку.
 */
const encode = (value: unknown) => base64(utf8(JSON.stringify(value)));
/**
 * Декодирует данные из ссылки входа.
 *
 * @param encoded — Закодированная строка.
 */
const decode = (encoded: string) => JSON.parse(string(bytes(encoded)));
/**
 * Выбирает префикс для этапа обмена.
 *
 * @param step — Этап протокола входа.
 */
const prefix = (step: string) => "meetspace/qr-" + step + "/v1";
/**
 * Формирует доказательство для текущего этапа подключения.
 *
 * @param step — Этап протокола входа.
 * @param c — Контекст текущей попытки входа.
 */
const proof = (step: string, c: Challenge) =>
  [
    prefix(step),
    serverOrigin(),
    c.id,
    c.publicKey,
    c.offer,
    ...(step === "start" ? [] : [c.nonce]),
  ].join("\n");
/**
 * Связывает попытку входа с аккаунтом и устройством.
 *
 * @param c — Контекст текущей попытки входа.
 * @param userId — Идентификатор пользователя.
 * @param deviceId — Идентификатор устройства.
 */
const binding = (c: Challenge, userId: string, deviceId: string) =>
  [serverOrigin(), c.id, userId, deviceId, c.publicKey, c.offer, c.nonce].join(
    "\n",
  );
/** Вычисляет срок действия ссылки входа. */
const linkExpiry = () => Date.now() + 5 * 60_000;
/**
 * Получает короткий код для сверки на двух устройствах.
 *
 * @param c — Контекст текущей попытки входа.
 */
const codeFor = (c: Challenge) => fingerprint(proof("compare", c));
/**
 * Отправляет запрос очередного этапа входа.
 *
 * @param path — Путь к запрашиваемому ресурсу.
 * @param body — Данные для отправки на сервер.
 * @param signal — Сигнал отмены операции.
 * @param isPublic — Допускается ли запрос до входа в аккаунт.
 */
const post = <T>(
  path: string,
  body: unknown,
  signal: AbortSignal,
  isPublic = false,
) =>
  request<T>("/auth/qr/" + path, {
    method: "POST",
    body,
    signal,
    public: isPublic,
    sessionCookie: path === "finish",
  });

// Only status polling may be retried automatically. Never repeat an approval
// or a session exchange on a transport error.
/**
 * Распознаёт временный сбой при ожидании подтверждения.
 *
 * @param error — Ошибка операции.
 */
export function temporaryPollFailure(error: unknown) {
  return (
    error instanceof TypeError ||
    (error instanceof ApiError && (error.status === 429 || error.status >= 500))
  );
}

/**
 * Создаёт ссылку приглашения на доверенном устройстве.
 *
 * @param rootKey — Открытый корневой ключ аккаунта.
 */
export function invitationURL(rootKey: string) {
  return (
    serverOrigin() +
    "/login#ms-invite=" +
    encode([1, crypto.randomUUID(), linkExpiry(), rootKey])
  );
}
/**
 * Проверяет и разбирает ссылку подключения.
 *
 * @param link — Ссылка для перехода.
 */
export function readLink(link: string) {
  if (link.length > 1024) throw invalid();
  const url = new URL(link);
  if (
    (url.protocol !== "https:" &&
      !(
        url.origin === serverOrigin() &&
        globalThis.isSecureContext &&
        url.protocol === "http:"
      )) ||
    url.search ||
    url.username ||
    url.password ||
    url.href !== link
  )
    throw invalid();
  const inviting =
    url.pathname === "/login" && url.hash.startsWith("#ms-invite=");
  const joining =
    url.pathname === "/app/settings" && url.hash.startsWith("#ms-request=");
  if (!inviting && !joining) throw invalid();
  const fields = decode(url.hash.slice(url.hash.indexOf("=") + 1));
  if (!Array.isArray(fields) || fields.length !== 4) throw invalid();
  const [v, id, expires, pin] = fields;
  if (
    v !== 1 ||
    typeof id !== "string" ||
    !uuid.test(id) ||
    typeof pin !== "string" ||
    bytes(pin).length !== 32
  )
    throw invalid();
  checkTime(expires);
  return {
    inviting,
    origin: url.origin,
    id: id as string,
    expires: expires as number,
    pin,
  };
}

// Only public commitments go into URL fragments. No refresh token, private key,
// account name or server credential may travel through the QR or a redirect.
/**
 * Регистрирует новую попытку входа с приглашением или без него.
 *
 * @param invitation — Приглашение доверенного устройства.
 * @param signal — Сигнал отмены операции.
 */
export async function beginLogin(invitation: string, signal: AbortSignal) {
  const link = invitation ? readLink(invitation) : undefined;
  if (link && (!link.inviting || link.origin !== serverOrigin()))
    throw invalid();
  const id = link?.id ?? crypto.randomUUID();
  const signing = await (await suite()).signature.keygen();
  const keys = await hpke.kem.generateKeyPair();
  const details: Offer = {
    deviceId: crypto.randomUUID(),
    ephemeral: base64(
      new Uint8Array(await hpke.kem.serializePublicKey(keys.publicKey)),
    ),
    expires: link?.expires ?? linkExpiry(),
    label: defaultLabel(),
    invitation: invitation ? await digest(invitation) : "",
  };
  const challenge: Challenge = {
    id,
    publicKey: base64(signing.publicKey),
    offer: encode(details),
    nonce: "",
  };
  const signKey = base64(signing.signKey);
  const signature = await sign(signKey, proof("start", challenge));
  const { nonce } = await post<{ nonce: string }>(
    "start",
    { id, publicKey: challenge.publicKey, offer: challenge.offer, signature },
    signal,
    true,
  );
  if (!uuid.test(nonce)) throw invalid();
  challenge.nonce = nonce;
  const qr =
    serverOrigin() +
    "/app/settings#ms-request=" +
    encode([1, id, details.expires, await digest(proof("compare", challenge))]);
  return {
    challenge,
    details,
    signKey,
    privateKey: keys.privateKey,
    rootKey: link?.pin,
    qr,
    fingerprint: await codeFor(challenge),
  };
}
export type LoginAttempt = Awaited<ReturnType<typeof beginLogin>>;

/**
 * Получает запрос входа по содержимому QR-кода.
 *
 * @param qr — Содержимое QR-кода устройства.
 * @param signal — Сигнал отмены операции.
 */
export async function fetchRequest(qr: string, signal: AbortSignal) {
  const link = readLink(qr);
  if (link.origin !== serverOrigin()) throw invalid();
  const c = await post<Challenge & { signature: string }>(
    "request",
    { id: link.id },
    signal,
  ).catch((err) => {
    if (link.inviting && err instanceof ApiError && err.status === 404) return;
    throw err;
  });
  if (!c) return;
  if (
    c.id !== link.id ||
    !uuid.test(c.nonce) ||
    bytes(c.publicKey).length !== 32 ||
    c.offer.length > 2048
  )
    throw invalid();
  await verify(c.publicKey, proof("start", c), c.signature);
  const details: Offer = decode(c.offer);
  if (
    !uuid.test(details.deviceId) ||
    bytes(details.ephemeral).length !== 32 ||
    typeof details.label !== "string" ||
    !validLabel(details.label) ||
    details.expires !== link.expires
  )
    throw invalid();
  if (
    link.inviting
      ? details.invitation !== (await digest(qr))
      : details.invitation !== "" ||
        link.pin !== (await digest(proof("compare", c)))
  )
    throw invalid();
  checkTime(details.expires);
  return {
    challenge: c,
    details,
    label: details.label,
    qr,
    fingerprint: await codeFor(c),
    pin: link.inviting ? link.pin : undefined,
  };
}
export type LoginRequest = NonNullable<
  Awaited<ReturnType<typeof fetchRequest>>
>;

/**
 * Подтверждает вход и передачу истории выбранному устройству.
 *
 * @param userId — Идентификатор пользователя.
 * @param code — Резервный код восстановления доступа.
 * @param offer — Запрос на подтверждение входа.
 * @param signal — Сигнал отмены операции.
 */
export async function approveLogin(
  userId: string,
  code: string,
  offer: LoginRequest,
  signal: AbortSignal,
) {
  const { challenge: c, details, pin } = offer;
  checkTime(details.expires);
  const device = await currentDevice(userId);
  const { user } = await api.me(signal);
  if (
    !device ||
    user.id !== userId ||
    user.guestConferenceId ||
    (pin && device.rootKey !== pin)
  )
    throw invalid();
  const sender = await checkSender(
    userId,
    device.rootKey,
    device.deviceId,
    details.deviceId,
    signal,
  );
  if (sender.publicKey !== device.publicKey) throw invalid();
  const certificate = await approveDevice(
    userId,
    code,
    details.deviceId + "." + c.publicKey,
  );
  const recipientPublicKey = await hpke.kem.deserializePublicKey(
    bytes(details.ephemeral).buffer,
  );
  const context = await hpke.createSenderContext({ recipientPublicKey, info });
  const payload: Payload = {
    certificate,
    rootKey: device.rootKey,
    publicKey: device.publicKey,
    senderCertificate: sender.certificate,
    email: user.email,
    transfer: await sendHistory(device, details.deviceId, c.id, signal),
  };
  const aad = binding(c, userId, device.deviceId);
  const sealed = await context.seal(
    utf8(JSON.stringify(payload)).buffer,
    utf8(aad).buffer,
  );
  const frame = new Uint8Array(32 + sealed.byteLength);
  frame.set(new Uint8Array(context.enc));
  frame.set(new Uint8Array(sealed), 32);
  const data = base64(frame);
  const transcript = "\n" + aad + "\n" + data;
  checkTime(details.expires);
  await post(
    "approve",
    {
      id: c.id,
      deviceId: device.deviceId,
      data,
      signature: await sign(device.signKey, prefix("approve") + transcript),
      rootSignature: await sign(code.trim(), prefix("authorize") + transcript),
    },
    signal,
  );
}

/**
 * Готовит подтверждение для указанного действия входа.
 *
 * @param attempt — Текущая попытка входа по QR-коду.
 * @param action — Запрошенное действие.
 */
async function makeProof(attempt: LoginAttempt, action: "preview" | "finish") {
  checkTime(attempt.details.expires);
  return {
    id: attempt.challenge.id,
    signature: await sign(attempt.signKey, proof(action, attempt.challenge)),
  };
}
/**
 * Получает сведения о подтверждаемом аккаунте.
 *
 * @param attempt — Текущая попытка входа по QR-коду.
 * @param signal — Сигнал отмены операции.
 */
export async function previewLogin(attempt: LoginAttempt, signal: AbortSignal) {
  const preview = await post<Preview | { pending: true }>(
    "preview",
    await makeProof(attempt, "preview"),
    signal,
    true,
  );
  if ("pending" in preview) return;
  const { userId, pair } = preview;
  if (
    !uuid.test(userId) ||
    !uuid.test(pair.deviceId) ||
    pair.data.length > 8192
  )
    throw invalid();
  const { challenge: c, details } = attempt;
  const aad = binding(c, userId, pair.deviceId);
  const frame = bytes(pair.data);
  const context = await hpke.createRecipientContext({
    recipientKey: attempt.privateKey,
    enc: frame.slice(0, 32).buffer,
    info,
  });
  const payload: Payload = JSON.parse(
    string(
      new Uint8Array(
        await context.open(frame.slice(32).buffer, utf8(aad).buffer),
      ),
    ),
  );
  const { rootKey, publicKey, email } = payload;
  if (
    (attempt.rootKey && rootKey !== attempt.rootKey) ||
    typeof email !== "string" ||
    !email ||
    /[\p{Cc}\p{Cf}]/u.test(email)
  )
    throw invalid();
  const transcript = "\n" + aad + "\n" + pair.data;
  await verify(
    rootKey,
    certText({ userId, deviceId: pair.deviceId, publicKey }),
    payload.senderCertificate,
  );
  await verify(
    rootKey,
    certText({ userId, deviceId: details.deviceId, publicKey: c.publicKey }),
    payload.certificate,
  );
  await verify(publicKey, prefix("approve") + transcript, pair.signature);
  await verify(rootKey, prefix("authorize") + transcript, pair.rootSignature);
  return { preview, payload, attempt };
}
export type ApprovedLogin = NonNullable<
  Awaited<ReturnType<typeof previewLogin>>
>;

/**
 * Завершает обмен подтверждениями и принимает данные сеанса.
 *
 * @param attempt — Текущая попытка входа по QR-коду.
 * @param preview — Данные подтверждаемого аккаунта.
 * @param payload — Данные для завершения входа.
 * @param signal — Сигнал отмены операции.
 */
export async function finishLogin(
  { attempt, preview, payload }: ApprovedLogin,
  signal: AbortSignal,
) {
  const { challenge: c, details, signKey } = attempt;
  const { userId, pair } = preview;
  const { rootKey, certificate, transfer } = payload;
  const pending = {
    userId,
    deviceId: details.deviceId,
    rootKey,
    publicKey: c.publicKey,
    signKey,
  };
  return navigator.locks.request(
    "meetspace-enrol/" + userId,
    { signal },
    async () => {
      return withVault(userId, async (vault) => {
        const pin = await vault.get<string>("pin/" + userId);
        if (pin && pin !== rootKey) throw invalid();
        if (await vault.get("device"))
          throw new Error(
            "Это устройство уже подключено. Войдите обычным способом.",
          );
        const result = await post<LoginResponse & { pair: Pair }>(
          "finish",
          await makeProof(attempt, "finish"),
          signal,
          true,
        );
        if (
          result.user?.id !== userId ||
          result.user.email !== payload.email ||
          result.user.guestConferenceId ||
          !result.accessToken ||
          result.pair?.deviceId !== pair.deviceId ||
          result.pair.data !== pair.data ||
          result.pair.signature !== pair.signature ||
          result.pair.rootSignature !== pair.rootSignature
        )
          throw invalid();
        signal.throwIfAborted();
        await vault.save(
          {
            pending,
            ["pin/" + userId]: rootKey,
            pendingLink: {
              deviceId: pending.deviceId,
              certificate,
              source: pair.deviceId,
            },
            ...(transfer
              ? {
                  transfer: {
                    transfer,
                    target: pending.deviceId,
                    source: pair.deviceId,
                    id: c.id,
                  },
                }
              : {}),
          },
          [
            "pendingBatch",
            "bootstrap",
            "pendingAuthority",
            ...(!transfer ? ["transfer"] : []),
          ],
        );
        return result;
      });
    },
  );
}
