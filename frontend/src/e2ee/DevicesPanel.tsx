import { Fragment } from "react";
import {
  Clock3,
  Globe,
  Laptop,
  Monitor,
  QrCode,
  RefreshCw,
  ShieldCheck,
  Smartphone,
  Tablet,
  CircleMinus,
} from "lucide-react";
import { Button } from "../components/ui";
import { deviceInfo } from "./deviceInfo";
import { revoke, type Authority, type Device } from "./devices";
import type { Operation } from "./EncryptionPanel";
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
  const { title, os, browser, icon, ip, lastLoginAt } = info;
  const Icon = icons[icon];
  const version = [os, browser].filter(Boolean).join(" · ");
  const revokeLabel =
    "Отозвать доступ у устройства «" +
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
        <p>{version || "Версия ОС и браузера неизвестна"}</p>
      </div>
      {onRevoke && (
        <button
          type="button"
          className="icon-button device-revoke"
          title={revokeLabel}
          aria-label={revokeLabel}
          disabled={disabled}
          onClick={onRevoke}
        >
          <CircleMinus size={18} aria-hidden="true" />
          <span>Отозвать</span>
        </button>
      )}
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
    </li>
  );
}

export function DevicesPanel({
  userId,
  active,
  currentId,
  auth,
  busy,
  refreshing,
  onRefresh,
  onOpenEncryption,
  run,
}: {
  userId: string;
  active: Device[];
  currentId?: string;
  auth?: Authority;
  busy: boolean;
  refreshing: boolean;
  onRefresh: () => void;
  onOpenEncryption?: () => void;
  run: Operation;
}) {
  const entries = active.map((device) => ({
    device,
    info: deviceInfo(device),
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
  function disconnect(device: Device) {
    if (!auth) return;
    const warning =
      device.deviceId === currentId
        ? "Сначала сохраните резервный ключ или настройте ключ доступа. Без них вы можете потерять доступ к переписке. "
        : "";
    if (
      !window.confirm(
        warning +
          "Отозвать доступ к новым сообщениям у устройства «" +
          deviceInfo(device).title +
          "» (" +
          device.deviceId.slice(0, 8) +
          ")? Сеанс входа останется активным. Ранее полученные сообщения останутся на устройстве.",
      )
    )
      return;
    void run(async () => {
      await revoke(userId, auth.rootKey, auth.code, device.deviceId);
      return "Доступ к новым сообщениям отозван.";
    });
  }

  return (
    <>
      <div className="linked-devices-bar">
        <p>Подключено {active.length} из 5</p>
        <button
          type="button"
          className="icon-button"
          title="Обновить список"
          aria-label="Обновить список"
          disabled={busy || refreshing}
          onClick={onRefresh}
        >
          <RefreshCw
            size={17}
            className={refreshing ? "spin" : ""}
            aria-hidden="true"
          />
        </button>
      </div>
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
        {!auth
          ? "Управлять устройствами можно после восстановления доступа или с доверенного устройства."
          : active.length >= 5
            ? "Чтобы подключить ещё одно устройство, отзовите доступ у одного из пяти."
            : "Если вы не узнаёте устройство, отзовите у него доступ к новым сообщениям."}
      </p>
      {onOpenEncryption && (!auth || active.length < 5) && (
        <Button type="button" disabled={busy} onClick={onOpenEncryption}>
          <QrCode size={18} aria-hidden="true" />
          {auth
            ? "Подключить устройство"
            : currentId
              ? "Восстановить доступ"
              : "Подключить этот браузер"}
        </Button>
      )}
    </>
  );
}
