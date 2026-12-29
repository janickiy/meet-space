import { answer, ApiError } from "./api";
import {
  enter,
  post,
  defaultLabel,
  type Command,
  type Active,
} from "./runtime";
import { ensureDevice } from "../src/e2ee/bootstrap";
import {
  authority,
  register,
  rememberAuthority,
  replenish,
  requireRecovery,
} from "../src/e2ee/devices";
import {
  approveLogin,
  beginLogin,
  fetchRequest,
  finishLogin,
  invitationURL,
  previewLogin,
  readLink,
  temporaryPollFailure,
  type LoginRequest,
  type ApprovedLogin,
  type LoginAttempt,
} from "../src/e2ee/qrLogin";
import { receiveHistory } from "../src/e2ee/historyTransfer";
import {
  base64,
  bytes,
  string,
  clearHistoryThrough,
  eraseAccountVault,
  withVault,
} from "../src/e2ee/vault";
import { checkTime, uuid } from "../src/e2ee/pairingProtocol";
import { decryptRows, sendEncrypted } from "../src/e2ee/chat";
import {
  sealAttachment,
  decryptAttachment,
  type EncryptedFile,
} from "../src/e2ee/attachments";
import type { ChatMessage, ChatAttachment } from "../src/types";

const invalid = () => new Error("Проверьте сервер, аккаунт и код подключения.");
const needAuthority = () =>
  new Error("Подтвердите доступ резервным ключом на этом устройстве.");
function text(value: unknown) {
  if (typeof value !== "string") throw invalid();
  return value;
}
function identifier(value: unknown) {
  const id = text(value);
  if (!uuid.test(id)) throw invalid();
  return id;
}
let server: string | undefined;
function pinServer(raw: string) {
  const url = new URL(raw);
  if (url.origin !== raw || url.protocol !== "https:" || !url.hostname)
    throw invalid();
  if (server && server !== raw) throw invalid();
  server = raw;
}

// Never serialize the ephemeral keys. Bind each attempt to its original
// server and user, and require explicit confirmation before either side commits.
let joining: LoginAttempt | undefined;
let approved: ApprovedLogin | undefined;
let requested: LoginRequest | undefined;
let invitation: string | undefined;
let pairingOwner: string | undefined;
function reset() {
  joining = undefined;
  approved = undefined;
  requested = undefined;
  invitation = undefined;
  pairingOwner = undefined;
}
async function status(userId: string, signal: AbortSignal) {
  const { connected, list } = await ensureDevice(userId, signal);
  if (!connected) return { connected: false, canApprove: false, imported: 0 };
  const imported = (await receiveHistory(userId, signal)) ?? 0;
  if ((connected.remaining ?? 0) < 12) await replenish(userId, signal, list);
  return {
    connected: true,
    deviceId: connected.deviceId,
    canApprove: !!(await authority(userId)),
    imported,
  };
}
async function run({ op, origin, userId, signal, args: a = {} }: Active) {
  if (op === "cancel") {
    reset();
    return {};
  }
  pinServer(origin);
  const guest = ["begin", "preview", "finish"].includes(op);
  if (guest ? !!userId : !uuid.test(userId)) throw invalid();
  const owner = origin + "/" + userId;
  if (pairingOwner !== owner) reset();
  if (
    !window.isSecureContext ||
    !crypto.subtle ||
    !window.indexedDB ||
    !navigator.locks
  )
    throw new Error(
      "На устройстве недоступно защищённое хранилище. Обновите систему.",
    );
  switch (op) {
    case "eraseAccount":
      reset();
      await eraseAccountVault(userId);
      return {};
    case "bootstrap":
      return status(userId, signal);
    case "recover": {
      const code = text(a.code).trim();
      const { list, connected } = await ensureDevice(userId, signal);
      if (!list.rootKey) throw invalid();
      await requireRecovery(list.rootKey, code);
      if (!connected)
        await register(
          userId,
          list.rootKey,
          defaultLabel(),
          code,
          undefined,
          signal,
        );
      else await rememberAuthority(userId, list.rootKey, code, signal);
      return status(userId, signal);
    }
    case "recoveryKey": {
      const { connected } = await ensureDevice(userId, signal);
      const local = connected && (await authority(userId));
      if (!local) throw needAuthority();
      return { code: local.code };
    }
    case "invite": {
      reset();
      const { connected } = await ensureDevice(userId, signal);
      const local = connected && (await authority(userId));
      if (!local) throw needAuthority();
      invitation = invitationURL(local.rootKey);
      pairingOwner = owner;
      return { qr: invitation, expires: readLink(invitation).expires };
    }
    case "request": {
      const qr = text(a.qr);
      const link = readLink(qr);
      if (link.origin !== origin || (link.inviting && qr !== invitation))
        throw invalid();
      pairingOwner = owner;
      requested = undefined;
      const req = await fetchRequest(qr, signal).catch((e) => {
        if (!temporaryPollFailure(e)) throw e;
      });
      if (!req) return { pending: true };
      requested = req;
      return {
        pending: false,
        fingerprint: req.fingerprint,
        label: req.label,
        expires: req.details.expires,
      };
    }
    case "approve": {
      const req = requested;
      if (!req || req.fingerprint !== a.fingerprint) throw invalid();
      const code = (await authority(userId))?.code || a.code;
      if (!code) throw needAuthority();
      reset();
      await approveLogin(userId, text(code), req, signal);
      return { approved: true };
    }
    case "begin": {
      reset();
      const qr = a.qr == null ? "" : text(a.qr);
      if (qr && readLink(qr).origin !== origin) throw invalid();
      const req = await beginLogin(qr, signal);
      pairingOwner = owner;
      joining = req;
      return {
        qr: req.qr,
        fingerprint: req.fingerprint,
        expires: req.details.expires,
      };
    }
    case "preview": {
      if (!joining) throw invalid();
      checkTime(joining.details.expires);
      const proof =
        approved ??
        (await previewLogin(joining, signal).catch((e) => {
          if (!temporaryPollFailure(e)) throw e;
        }));
      if (!proof) return { pending: true };
      approved = proof;
      return {
        pending: false,
        email: proof.payload.email,
        fingerprint: proof.attempt.fingerprint,
      };
    }
    case "finish": {
      const proof = approved;
      if (!proof || proof.attempt.fingerprint !== a.fingerprint)
        throw invalid();
      reset();
      const { pair: _, ...login } = await finishLogin(proof, signal);
      return login;
    }
  }
  const conversation = identifier(a.conversation);
  const draftPath = (id: unknown) =>
    "upload/" + conversation + "/" + identifier(id);
  switch (op) {
    case "decrypt": {
      if (!Array.isArray(a.items)) throw invalid();
      // A server cannot provide "already decrypted" local file keys.
      const rows = (a.items as ChatMessage[]).map((row) => ({
        ...row,
        attachments: (row.attachments ?? []).map(
          ({ encryptedFile: _, ...file }) => file,
        ),
      }));
      return { items: await decryptRows(userId, conversation, rows) };
    }
    case "send": {
      const editing = (a.editing ?? undefined) as ChatMessage | undefined;
      if (
        editing &&
        (!uuid.test(editing.id) ||
          editing.senderId !== userId ||
          (editing.conversationId && editing.conversationId !== conversation))
      )
        throw invalid();
      const attachments = (a.attachments ??
        editing?.attachments ??
        []) as ChatAttachment[];
      const message = text(a.text);
      if (
        !Array.isArray(attachments) ||
        attachments.length > 5 ||
        (!message.trim() && !attachments.length) ||
        Array.from(message).length > 4000
      )
        throw invalid();
      const parent = editing ? editing.replyTo : a.replyTo;
      // New sends load the secret created by this installation. Never accept
      // an attachment key supplied by an upload server or notification.
      const files = editing
        ? attachments
        : await withVault(userId, async (vault) =>
            Promise.all(
              attachments.map(async (file) => ({
                ...file,
                encryptedFile: await vault.get<EncryptedFile>(
                  draftPath(file.id),
                ),
              })),
            ),
          );
      const posted = await sendEncrypted(
        userId,
        conversation,
        {
          text: message,
          clientRequestId: identifier(
            editing?.clientRequestId ?? a.clientRequestId,
          ),
          replyTo: parent ? identifier(parent) : undefined,
          attachmentIds: attachments.map((file) => identifier(file.id)),
        },
        files,
        editing,
      );
      if (!editing && files.length)
        await withVault(userId, (v) =>
          v.save(
            {},
            files.map((f) => draftPath(f.id)),
          ),
        );
      return posted;
    }
    case "sealFile": {
      const file = new File([bytes(text(a.data))], text(a.filename), {
        type: text(a.mimeType),
      });
      const sealed = await sealAttachment(
        conversation,
        identifier(a.id),
        file,
        signal,
      );
      await withVault(userId, (v) =>
        v.save({ [draftPath(a.id)]: sealed.metadata }),
      );
      return {
        data: base64(new Uint8Array(await sealed.file.arrayBuffer())),
        encryptedFile: sealed.metadata,
      };
    }
    case "discardFile": {
      await withVault(userId, (v) => v.save({}, [draftPath(a.id)]));
      return {};
    }
    case "openFile": {
      const file = await decryptAttachment(
        conversation,
        a.encryptedFile as EncryptedFile,
        new Blob([bytes(text(a.data))]),
        signal,
      );
      return { data: base64(new Uint8Array(await file.arrayBuffer())) };
    }
    case "clearHistory": {
      await clearHistoryThrough(userId, conversation, Number(a.cutoff));
      return {};
    }
    default:
      throw invalid();
  }
}

// A call owns all its HTTP operations, including nested MLS roster lookups.
// Response delivery and cancellation are out-of-band to avoid deadlocking a
// vault transaction. A late HTTP reply cannot resume another account's call.
const controllers = new Map<string, AbortController>();
let queue = Promise.resolve();
async function execute(call: Command, ctrl: AbortController) {
  const { id } = call;
  const active = { ...call, signal: ctrl.signal };
  enter(active);
  try {
    ctrl.signal.throwIfAborted();
    const value = await run(active);
    ctrl.signal.throwIfAborted();
    post({ type: "result", id, ok: true, value });
  } catch (err) {
    if (ctrl.signal.aborted) reset();
    const message = ctrl.signal.aborted
      ? "Операция отменена."
      : err instanceof Error && /^[А-ЯЁ]/.test(err.message)
        ? err.message
        : "Не удалось выполнить операцию шифрования.";
    post({
      type: "result",
      id,
      ok: false,
      status: err instanceof ApiError ? err.status : 409,
      error: message,
    });
  } finally {
    controllers.delete(id);
    enter();
  }
}
function receive(encoded: string) {
  const call = JSON.parse(string(bytes(encoded)));
  if (!call || typeof call.id !== "string" || !call.id || call.id.length > 128)
    return;
  if (call.type === "response") return answer(call);
  if (call.type === "cancel") {
    controllers.get(call.id)?.abort();
    return;
  }
  if (call.type !== "call" || controllers.has(call.id)) return;
  const ctrl = new AbortController();
  controllers.set(call.id, ctrl);
  queue = queue.then(
    () => execute(call, ctrl),
    () => execute(call, ctrl),
  );
}
Object.defineProperty(window, "MeetSpaceE2EE", {
  value: Object.freeze({ receive }),
});
post({ type: "ready" });
