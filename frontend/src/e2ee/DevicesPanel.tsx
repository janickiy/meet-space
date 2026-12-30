import { Fragment, useState } from "react";
import {
  Clock3,
  Globe,
  Laptop,
  LogOut,
  Monitor,
  QrCode,
  ShieldCheck,
  Smartphone,
  Tablet,
} from "lucide-react";
import { Button } from "../components/ui";
import { defaultLabel } from "./bootstrap";
import { deviceInfo, deviceVersion } from "./deviceInfo";
import { revoke, type Authority, type Device } from "./devices";
import type { Operation } from "./EncryptionPanel";
import { ApprovePairing, ShowPairing } from "./Pairing";
import { SecurityRow } from "./SecurityRow";
import "./devices.css";

const icons = {
  desktop: Monitor,
  laptop: Laptop,
  browser: Globe,
  phone: Smartphone,
  tablet: Tablet,
};

const loginDate = new Intl.DateTimeFormat("ru-RU", {
  day: "numeric",
  month: "short",
  year: "numeric",
  hour: "2-digit",
  minute: "2-digit",
});

/**
 * Показывает сведения о сеансе и действие завершения.
 *
 * @param device — Данные устройства.
 * @param info — Подписи и версия клиента для строки устройства.
 * @param current — Относится ли запись к текущему браузеру.
 * @param duplicate — Есть ли другое устройство с таким же названием.
 * @param disabled — Заблокировано ли действие.
 * @param onRevoke — Запрос завершения сеанса устройства.
 */
function DeviceRow({
  device,
  info,
  current,
  duplicate,
  disabled,
  onRevoke,
}: {
  device: Device;
  info: ReturnType<typeof deviceInfo>;
  current: boolean;
  duplicate: boolean;
  disabled: boolean;
  onRevoke?: () => void;
}) {
  const { title, icon, ip, lastLoginAt } = info;
  const Icon = icons[icon];
  const revokeLabel =
    "Завершить сеанс на устройстве «" +
    title +
    "»" +
    (duplicate ? " " + device.deviceId.slice(0, 8) : "");
  return (
    <li className="linked-device">
      <span className="security-icon">
        <Icon size={24} aria-hidden="true" />
      </span>
      <div className="linked-device-main">
        <div className="linked-device-name">
          <strong>
            <bdi>{title}</bdi>
            {duplicate && (
              <small className="muted"> · {device.deviceId.slice(0, 8)}</small>
            )}
          </strong>
          {current && (
            <span className="linked-device-current">
              <ShieldCheck size={14} aria-hidden="true" />
              Это устройство
            </span>
          )}
        </div>
        <p>{deviceVersion(info)}</p>
      </div>
      <dl className="linked-device-meta">
        <div>
          <dt>
            <Globe size={14} aria-hidden="true" />
            IP
          </dt>
          <dd>
            {ip ? (
              <bdi dir="ltr">
                {ip.split(/(?<=:)/).map((part, index) => (
                  <Fragment key={index}>
                    {index > 0 && <wbr />}
                    {part}
                  </Fragment>
                ))}
              </bdi>
            ) : (
              "Нет данных"
            )}
          </dd>
        </div>
        <div>
          <dt>
            <Clock3 size={14} aria-hidden="true" />
            Последний вход
          </dt>
          <dd>
            {lastLoginAt ? (
              <time dateTime={lastLoginAt}>
                {loginDate.format(new Date(lastLoginAt))}
              </time>
            ) : (
              "Нет данных"
            )}
          </dd>
        </div>
      </dl>
      {onRevoke && (
        <button
          type="button"
          className="icon-button device-revoke"
          title={revokeLabel}
          aria-label={revokeLabel}
          disabled={disabled}
          onClick={onRevoke}
        >
          <LogOut size={18} aria-hidden="true" />
          <span>Завершить сеанс</span>
        </button>
      )}
    </li>
  );
}

/**
 * Показывает подключённые устройства, ограничения и варианты подключения.
 *
 * @param userId — Идентификатор пользователя.
 * @param rootKey — Открытый корневой ключ аккаунта.
 * @param active — Список действующих устройств.
 * @param currentId — Идентификатор устройства этого браузера.
 * @param auth — Локальные полномочия для управления устройствами.
 * @param busy — Признак выполняющейся операции.
 * @param onOpenEncryption — Открытие раздела восстановления доступа.
 * @param run — Функция запуска действия с обработкой результата.
 */
export function DevicesPanel({
  userId,
  rootKey,
  active,
  currentId,
  auth,
  busy,
  onOpenEncryption,
  run,
}: {
  userId: string;
  rootKey: string;
  active: Device[];
  currentId?: string;
  auth?: Authority;
  busy: boolean;
  onOpenEncryption?: () => void;
  run: Operation;
}) {
  const [label, setLabel] = useState(defaultLabel);
  const full = active.length >= 5;
  const pairingLink =
    location.hash.startsWith("#ms-request=") ||
    location.hash.startsWith("#ms-pair=");
  const entries = active.map((device) => ({
    device,
    info: deviceInfo(device, device.deviceId === currentId),
  }));
  const titles = entries.map(({ info }) => info.title);
  const ordered = entries.sort(({ device: a }, { device: b }) => {
    if (a.deviceId === b.deviceId) return 0;
    if (a.deviceId === currentId) return -1;
    if (b.deviceId === currentId) return 1;
    return (
      (Date.parse(b.lastLoginAt || "") || 0) -
      (Date.parse(a.lastLoginAt || "") || 0)
    );
  });
  /**
   * Подтверждает отзыв доступа выбранного устройства.
   *
   * @param device — Данные устройства.
   */
  function disconnect(device: Device) {
    if (!auth) return;
    const warning =
      device.deviceId === currentId
        ? "Сначала сохраните резервный ключ или настройте ключ доступа. Без них вы можете потерять доступ к переписке. "
        : "";
    if (
      !window.confirm(
        warning +
          "Завершить сеанс шифрования на устройстве «" +
          deviceInfo(device, device.deviceId === currentId).title +
          "» (" +
          device.deviceId.slice(0, 8) +
          ")? Оно перестанет получать новые зашифрованные сообщения. Вход в аккаунт и ранее полученные сообщения сохранятся.",
      )
    )
      return;
    void run(async () => {
      await revoke(userId, auth.rootKey, auth.code, device.deviceId);
      return "Сеанс шифрования завершён.";
    });
  }

  return (
    <>
      {!full && (auth || !currentId) && (
        <div className="security-group">
          <SecurityRow
            icon={QrCode}
            title="Подключить устройство по QR-коду"
            description="Вход и перенос истории сообщений"
            initiallyOpen={pairingLink || !currentId}
          >
            {auth ? (
              <ApprovePairing
                userId={userId}
                rootKey={rootKey}
                code={auth.code}
              />
            ) : (
              <>
                <label>
                  Название устройства
                  <input
                    maxLength={50}
                    value={label}
                    onChange={(e) => setLabel(e.target.value)}
                  />
                </label>
                <p>
                  Покажите QR-код доверенному устройству, чтобы подключить этот
                  браузер и перенести историю.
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
          </SecurityRow>
        </div>
      )}
      <p className="linked-devices-count">Подключено {active.length} из 5</p>
      {ordered.length ? (
        <ul
          className="linked-devices"
          aria-label="Устройства с доступом к переписке"
        >
          {ordered.map(({ device, info }) => (
            <DeviceRow
              info={info}
              key={device.deviceId}
              device={device}
              current={device.deviceId === currentId}
              duplicate={
                titles.indexOf(info.title) !== titles.lastIndexOf(info.title)
              }
              disabled={busy}
              onRevoke={auth ? () => disconnect(device) : undefined}
            />
          ))}
        </ul>
      ) : (
        <p>Нет устройств с доступом к переписке.</p>
      )}
      <p className="security-description">
        {full
          ? "Подключено пять устройств. Чтобы подключить новое, завершите один из сеансов с доверенного устройства."
          : !auth
            ? "Управлять устройствами можно после восстановления доступа или с доверенного устройства."
            : "Если вы не узнаёте устройство, завершите на нём сеанс шифрования."}
      </p>
      {onOpenEncryption && !auth && (
        <Button type="button" disabled={busy} onClick={onOpenEncryption}>
          Восстановить доступ
        </Button>
      )}
    </>
  );
}
