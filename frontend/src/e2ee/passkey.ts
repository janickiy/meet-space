import { requireRecovery, type Authority } from "./devices";
import { getSync, putSync, verifySync, type SyncInfo } from "./sync";
import { base64, bytes, seal, unseal, utf8, string } from "./vault";

// WebAuthn is used here solely to unwrap an existing encryption identity.
// It does not authenticate a user to the API or replace the login session.
type Envelope = {
  v: 1;
  credentialId: string;
  salt: string;
  iv: string;
  ciphertext: string;
};
export type Passkey = SyncInfo & { envelope: Envelope };
const random = () => crypto.getRandomValues(new Uint8Array(32));
const unsupported =
  "Для этого ключа доступа недоступна функция PRF. Используйте другой менеджер ключей или сохраните резервный ключ.";
const prefix = "meetspace/passkey/v1";
function context(
  userId: string,
  rootKey: string,
  id: string,
  credentialId: string,
) {
  return [prefix, location.origin, userId, rootKey, id, credentialId].join(
    "\n",
  );
}
function checkSupport() {
  if (
    !globalThis.isSecureContext ||
    !window.PublicKeyCredential ||
    !navigator.credentials ||
    window.top !== window
  )
    throw new Error(
      "Откройте MeetSpace в отдельном окне браузера с поддержкой ключей доступа.",
    );
}
function checked(result: Credential | null) {
  if (!(result instanceof PublicKeyCredential))
    throw new Error("Не удалось получить ключ доступа.");
  const authData =
    result.response instanceof AuthenticatorAttestationResponse
      ? result.response.getAuthenticatorData()
      : (result.response as AuthenticatorAssertionResponse).authenticatorData;
  // Flags UP (user present) and UV (verified). Browser enforces UV as well.
  if ((new Uint8Array(authData)[32] & 5) !== 5)
    throw new Error("Подтвердите действие на устройстве.");
  return result;
}
async function evaluate(
  credentialId: string,
  salt: Uint8Array<ArrayBuffer>,
  signal?: AbortSignal,
) {
  const credential = checked(
    await navigator.credentials.get({
      signal,
      publicKey: {
        challenge: random(),
        rpId: location.hostname,
        timeout: 90000,
        userVerification: "required",
        allowCredentials: [{ type: "public-key", id: bytes(credentialId) }],
        extensions: { prf: { eval: { first: salt } } },
      },
    }),
  );
  if (base64(new Uint8Array(credential.rawId)) !== credentialId)
    throw new Error("Выбран другой ключ доступа.");
  return credential.getClientExtensionResults().prf?.results?.first;
}
async function wrappingKey(
  output: BufferSource | undefined,
  salt: Uint8Array<ArrayBuffer>,
  info: string,
) {
  if (!output || output.byteLength !== 32) throw new Error(unsupported);
  const raw = await crypto.subtle.importKey("raw", output, "HKDF", false, [
    "deriveKey",
  ]);
  return crypto.subtle.deriveKey(
    { name: "HKDF", hash: "SHA-256", info: utf8(info), salt },
    raw,
    { name: "AES-GCM", length: 256 },
    false,
    ["encrypt", "decrypt"],
  );
}

export async function createPasskey(
  userId: string,
  auth: Authority,
  signal?: AbortSignal,
) {
  checkSupport();
  const id = crypto.randomUUID();
  const salt = random();
  const result = checked(
    await navigator.credentials.create({
      signal,
      publicKey: {
        challenge: random(),
        rp: { name: "MeetSpace", id: location.hostname },
        user: {
          id: random(),
          name: "MeetSpace " + userId.slice(0, 8) + " · " + id.slice(0, 4),
          displayName: "Восстановление переписки MeetSpace",
        },
        timeout: 90000,
        attestation: "none",
        pubKeyCredParams: [
          { type: "public-key", alg: -7 },
          { type: "public-key", alg: -257 },
        ],
        authenticatorSelection: {
          residentKey: "required",
          userVerification: "required",
        },
        extensions: { prf: { eval: { first: salt } } },
      },
    }),
  );
  const credentialId = base64(new Uint8Array(result.rawId));
  const prf = result.getClientExtensionResults().prf;
  if (!prf?.results && !prf?.enabled) throw new Error(unsupported);
  const info = context(userId, auth.rootKey, id, credentialId);
  const output =
    prf.results?.first ?? (await evaluate(credentialId, salt, signal));
  const key = await wrappingKey(output, salt, info);
  const { iv, ciphertext } = await seal(key, info, { code: auth.code });
  const envelope: Envelope = {
    v: 1,
    credentialId,
    salt: base64(salt),
    iv: base64(iv),
    ciphertext: base64(new Uint8Array(ciphertext)),
  };
  await putSync(
    userId,
    "recovery",
    id,
    auth.deviceId,
    auth.code,
    1,
    base64(utf8(JSON.stringify(envelope))),
    signal,
  );
}

// Verify before asking the OS for a credential. Only the signed ciphertext is cached.
export async function loadPasskey(
  userId: string,
  rootKey: string,
  info: SyncInfo,
  signal?: AbortSignal,
): Promise<Passkey> {
  const record = await getSync("recovery", info.id, signal);
  await verifySync(userId, "recovery", record, rootKey);
  const envelope: Envelope = JSON.parse(string(bytes(record.data)));
  if (
    record.revision !== 1 ||
    record.deviceId !== info.deviceId ||
    record.revision !== info.revision ||
    envelope.v !== 1 ||
    !envelope.credentialId ||
    bytes(envelope.credentialId).length > 1023 ||
    bytes(envelope.salt).length !== 32 ||
    bytes(envelope.iv).length !== 12 ||
    bytes(envelope.ciphertext).length < 17
  )
    throw new Error("Данные восстановления повреждены.");
  return { ...info, envelope };
}
export async function recoverPasskey(
  userId: string,
  rootKey: string,
  item: Passkey,
  signal?: AbortSignal,
) {
  checkSupport();
  const { credentialId, iv, ciphertext } = item.envelope;
  const salt = bytes(item.envelope.salt);
  const info = context(userId, rootKey, item.id, credentialId);
  const output = await evaluate(credentialId, salt, signal);
  const key = await wrappingKey(output, salt, info);
  try {
    const { code } = await unseal<{ code: string }>(key, info, {
      iv: bytes(iv),
      ciphertext: bytes(ciphertext).buffer,
    });
    await requireRecovery(rootKey, code);
    return code;
  } catch {
    throw new Error(
      "Не удалось открыть резервный ключ с помощью этого ключа доступа.",
    );
  }
}
