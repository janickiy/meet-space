import { useState, useEffect } from "react";
import { skipToken, useQuery } from "@tanstack/react-query";
import { Check, Copy, Fingerprint, KeyRound, QrCode } from "lucide-react";
import { Button, ErrorNotice } from "../components/ui";
import {
  register,
  rememberAuthority,
  requireRecovery,
  revoke,
  dismissRecoveryReminder,
  type Authority,
  type Device,
} from "./devices";
import { defaultLabel } from "./bootstrap";
import { listSync, deleteSync } from "./sync";
import { createPasskey, loadPasskey, recoverPasskey } from "./passkey";
import { ShowPairing, ApprovePairing } from "./Pairing";
import { SecurityRow } from "./SecurityRow";
import { BackupSettings } from "./BackupSettings";
import type { Operation } from "./EncryptionPanel";

function CopyCode({ value, label }: { value: string; label: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <div className="encryption-code">
      <code>{value}</code>
      <button
        type="button"
        className="icon-button"
        title={label}
        aria-label={label}
        onClick={() =>
          void navigator.clipboard
            ?.writeText(value)
            .then(() => setCopied(true))
            .catch(() => setCopied(false))
        }
      >
        {copied ? <Check size={18} /> : <Copy size={18} />}
      </button>
    </div>
  );
}

export function RecoverySettings({
  userId,
  rootKey,
  connected,
  startPairing,
  active,
  auth,
  run,
  busy,
}: {
  userId: string;
  rootKey: string;
  connected: boolean;
  startPairing: boolean;
  active: Device[];
  auth?: Authority;
  run: Operation;
  busy: boolean;
}) {
  const [label, setLabel] = useState(defaultLabel);
  const [code, setCode] = useState("");
  const [reveal, setReveal] = useState(false);
  const transfer = useQuery<string>({
    queryKey: ["e2ee-transfer", userId],
    queryFn: skipToken,
  });
  const pairing =
    startPairing ||
    location.hash.startsWith("#ms-request=") ||
    location.hash.startsWith("#ms-pair=");
  const [replace, setReplace] = useState("");
  const full = !connected && active.length >= 5;
  const target = active.find((d) => d.deviceId === replace);
  const disabled = busy || (!connected && !label.trim()) || (full && !target);
  const passkeys = useQuery({
    queryKey: ["e2ee-recovery", userId, rootKey],
    retry: false,
    gcTime: 0,
    queryFn: async ({ signal }) => {
      const list = await listSync("recovery", signal);
      return Promise.all(
        list.map((info) => loadPasskey(userId, rootKey, info, signal)),
      );
    },
  });
  useEffect(() => {
    if (!reveal) return;
    const timer = setTimeout(() => setReveal(false), 60_000);
    const hide = () => {
      if (document.hidden) setReveal(false);
    };
    document.addEventListener("visibilitychange", hide);
    return () => {
      clearTimeout(timer);
      document.removeEventListener("visibilitychange", hide);
    };
  }, [reveal]);
  async function recover(secret: string, signal: AbortSignal) {
    if (connected) await rememberAuthority(userId, rootKey, secret, signal);
    else {
      if (full) {
        if (!target) throw new Error("Выберите устройство для замены.");
        await requireRecovery(rootKey, secret);
        signal.throwIfAborted();
        if (
          !window.confirm(
            "Отключить устройство «" +
              target.label +
              "» и подключить этот браузер?",
          )
        )
          return "Замена отменена.";
        await revoke(userId, rootKey, secret, target.deviceId);
      }
      await register(userId, rootKey, label, secret, undefined, signal);
    }
    setCode("");
    return "Доступ восстановлен. Для старых сообщений выберите копию в разделе «История сообщений».";
  }

  return (
    <>
      {!connected && (
        <>
          <label>
            Название устройства
            <input
              maxLength={50}
              value={label}
              onChange={(e) => setLabel(e.target.value)}
            />
          </label>
          {full ? (
            <label>
              Подключено пять устройств. Выберите, какое отключить после
              восстановления.
              <select
                value={replace}
                onChange={(e) => setReplace(e.target.value)}
              >
                <option value="">Выберите устройство</option>
                {active.map((d) => (
                  <option key={d.deviceId} value={d.deviceId}>
                    {d.label} · {d.deviceId.slice(0, 8)}
                  </option>
                ))}
              </select>
            </label>
          ) : (
            <>
              <p>
                Покажите QR-код доверенному устройству. Доступная на нём история
                перенесётся автоматически.
              </p>
              {!busy && (
                <ShowPairing
                  userId={userId}
                  rootKey={rootKey}
                  label={label}
                  onConnected={() =>
                    run(
                      async () =>
                        "Браузер подключён. Доступная история загрузится автоматически.",
                    )
                  }
                />
              )}
            </>
          )}
        </>
      )}
      {transfer.data && <p role="status">{transfer.data}</p>}
      {auth && (
        <div className="security-group">
          <SecurityRow
            icon={QrCode}
            title="Подключить устройство по QR-коду"
            description="Вход и перенос истории сообщений"
            initiallyOpen={pairing}
          >
            {active.length >= 5 ? (
              <p>
                Откройте «Мои устройства» и отключите одно из пяти устройств.
              </p>
            ) : (
              <ApprovePairing
                userId={userId}
                rootKey={rootKey}
                code={auth.code}
              />
            )}
          </SecurityRow>
        </div>
      )}
      <div className="security-recovery">
        <h3>{auth ? "Восстановление доступа" : "Восстановить доступ"}</h3>
        {!auth && connected && (
          <p>Чтобы управлять устройствами и копиями, восстановите доступ.</p>
        )}
        {auth && !passkeys.data?.length && (
          <p>
            До очистки браузера создайте ключ доступа или сохраните резервный
            ключ.
          </p>
        )}
      </div>
      <div className="security-group">
        {(auth || !!passkeys.data?.length) && (
          <SecurityRow
            icon={Fingerprint}
            title="Ключ доступа"
            description={
              passkeys.data?.length
                ? "Подключено ключей — " + passkeys.data.length
                : "Face ID, Touch ID или PIN-код"
            }
            initiallyOpen={!auth}
          >
            <p>
              Для восстановления через Passkey нужен менеджер ключей с
              поддержкой PRF.
            </p>
            {passkeys.data?.map((item) => (
              <div className="encryption-device" key={item.id}>
                <span>
                  Ключ доступа ·{" "}
                  {new Date(item.updatedAt).toLocaleDateString("ru-RU")} ·{" "}
                  {item.id.slice(0, 4)}
                </span>
                {auth ? (
                  <Button
                    variant="outline"
                    disabled={busy}
                    onClick={() => {
                      if (
                        window.confirm(
                          "Отключить восстановление этим ключом? Запись в менеджере ключей останется. Убедитесь, что у вас есть другой способ восстановления.",
                        )
                      )
                        void run(async (signal) => {
                          await deleteSync(
                            userId,
                            "recovery",
                            item,
                            auth.deviceId,
                            auth.code,
                            signal,
                          );
                          return "Восстановление этим ключом отключено.";
                        });
                    }}
                  >
                    Отключить
                  </Button>
                ) : (
                  <Button
                    disabled={disabled}
                    onClick={() =>
                      void run(async (signal) =>
                        recover(
                          await recoverPasskey(userId, rootKey, item, signal),
                          signal,
                        ),
                      )
                    }
                  >
                    Восстановить через Passkey
                  </Button>
                )}
              </div>
            ))}
            {auth && passkeys.data && passkeys.data.length < 5 && (
              <Button
                variant={passkeys.data.length ? "outline" : "primary"}
                disabled={busy}
                onClick={() =>
                  void run(async (signal) => {
                    await createPasskey(userId, auth, signal);
                    await dismissRecoveryReminder(userId);
                    return "Ключ доступа готов. Для истории включите резервное копирование.";
                  })
                }
              >
                Создать ключ доступа
              </Button>
            )}
          </SecurityRow>
        )}
        {passkeys.isPending && <p role="status">Ищем ключи доступа…</p>}
        {passkeys.error && (
          <ErrorNotice>
            Не удалось проверить ключи доступа. Попробуйте обновить страницу.
          </ErrorNotice>
        )}
        {auth ? (
          <SecurityRow
            icon={KeyRound}
            title="Сохранить резервный ключ"
            description="На случай потери устройства"
            onClose={() => setReveal(false)}
          >
            <p>
              Храните этот ключ в менеджере паролей. Он позволяет подключать
              устройства и открывать копии переписки. Никому его не передавайте.
            </p>
            <Button variant="outline" onClick={() => setReveal(!reveal)}>
              {reveal ? "Скрыть ключ" : "Показать резервный ключ"}
            </Button>
            {reveal && (
              <CopyCode label="Скопировать резервный ключ" value={auth.code} />
            )}
          </SecurityRow>
        ) : (
          <SecurityRow
            icon={KeyRound}
            title="Использовать резервный ключ"
            description="Введите ранее сохранённый ключ"
            onClose={() => setCode("")}
          >
            <label>
              Резервный ключ или прежний ключ восстановления
              <input
                type="password"
                autoComplete="off"
                spellCheck={false}
                value={code}
                onChange={(e) => setCode(e.target.value.trim())}
              />
            </label>
            <Button
              disabled={disabled || !code}
              onClick={() => void run((signal) => recover(code, signal))}
            >
              Восстановить по ключу
            </Button>
          </SecurityRow>
        )}
        {auth && (
          <BackupSettings
            userId={userId}
            auth={auth}
            run={run}
            busy={busy}
            active={active}
          />
        )}
      </div>
    </>
  );
}
