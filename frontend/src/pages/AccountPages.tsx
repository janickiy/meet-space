import {
  lazy,
  Suspense,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
} from "react";
import type { KeyboardEvent, SubmitEvent } from "react";
import {
  Bell,
  LockKeyhole,
  MonitorSmartphone,
  ArrowLeft,
  CalendarDays,
  ChevronRight,
  Moon,
  Palette,
  Mic,
  Video,
  Sun,
  UserRound,
  UsersRound,
} from "lucide-react";
import { useAuth } from "../auth";
import { AccountManagement } from "../components/AccountManagement";
import { ProfileAvatarEditor } from "../components/ProfileAvatarEditor";
import { PRODUCT_NAME } from "../brand";
import { formatDate } from "../utils";
import { Button, ErrorNotice } from "../components/ui";
import { IntegrationsSettings } from "../components/IntegrationsSettings";
import { AudioSettings, VideoSettings } from "../components/DeviceSettings";
import { TEXT_SIZE_OPTIONS, useAppearance } from "../appearance";
import type { TextSize } from "../appearance";
import "./history-notifications.css";

const EncryptionPanel = lazy(() => import("../e2ee/EncryptionPanel"));
const profileBioLimit = 1000;

/**
 * Определяет раздел настроек по фрагменту ссылки.
 *
 * @param hash — Фрагмент адреса после символа решётки.
 */
function securitySection(hash: string) {
  if (hash === "#encryption") return "encryption";
  if (
    hash === "#devices" ||
    hash.startsWith("#ms-request=") ||
    hash.startsWith("#ms-pair=")
  )
    return "devices";
}

/** Показывает вкладки профиля, устройств, уведомлений и оформления внутри диалога аккаунта.
 * @return Содержимое настроек вместе с управлением шифрованием чатов.
 */
export function SettingsPage() {
  const { user, updateProfile } = useAuth();
  const [name, setName] = useState(user?.displayName || "");
  const [bio, setBio] = useState(user?.bio ?? "");
  const [saving, setSaving] = useState(false);
  const [profileError, setProfileError] = useState<unknown>();
  const [profileValidation, setProfileValidation] = useState("");
  const [saved, setSaved] = useState(false);
  const appearance = useAppearance();
  const guest = Boolean(user?.guestConferenceId);
  const managed = user?.authSource === "ldap";
  const nameChanged = !managed && name.trim() !== (user?.displayName || "");
  const bioChanged = bio !== (user?.bio ?? "");
  const bioLength = Array.from(bio).length;
  const bioTooLong = bioLength > profileBioLimit;
  const tabs = [
    ...(!guest
      ? [
          { id: "profile", label: "Профиль", Icon: UserRound },
          { id: "accounts", label: "Аккаунты", Icon: UsersRound },
          { id: "encryption", label: "Шифрование", Icon: LockKeyhole },
          { id: "devices", label: "Мои устройства", Icon: MonitorSmartphone },
        ]
      : []),
    { id: "audio", label: "Аудио", Icon: Mic },
    { id: "video", label: "Видео", Icon: Video },
    ...(!guest
      ? [{ id: "notifications", label: "Уведомления", Icon: Bell }]
      : []),
    { id: "appearance", label: "Оформление", Icon: Palette },
  ] as const;
  const [activeSection, setActiveSection] = useState<string>(() => {
    const section = window.location.hash;
    const security = !guest && securitySection(section);
    if (security) return security;
    if (section === "#accounts" && !guest) return "accounts";
    return ["#audio-video", "#audio-settings"].includes(section)
      ? "audio"
      : section === "#video-settings"
        ? "video"
        : section === "#notification-settings" && !guest
          ? "notifications"
          : section === "#appearance-settings"
            ? "appearance"
            : guest
              ? "audio"
              : "profile";
  });
  const prefix = useId();
  const tabButtons = useRef<(HTMLButtonElement | null)[]>([]);
  const [horizontalTabs, setHorizontalTabs] = useState(
    () => window.matchMedia?.("(max-width: 767px)").matches ?? false,
  );
  const [mobileSectionOpen, setMobileSectionOpen] = useState(() =>
    Boolean(window.location.hash),
  );
  const panel = useRef<HTMLDivElement>(null);
  const [securityVisit, setSecurityVisit] = useState(0);
  useEffect(() => {
    if (guest) return;
    // A camera may open the QR link in the existing settings tab.
    /** Открывает раздел настроек, указанный в адресе. */
    function openSecurityLink() {
      const section = securitySection(window.location.hash);
      if (!section) return;
      setActiveSection(section);
      setMobileSectionOpen(true);
      setSecurityVisit((visit) => visit + 1);
      requestAnimationFrame(() => panel.current?.focus());
    }
    window.addEventListener("hashchange", openSecurityLink);
    return () => window.removeEventListener("hashchange", openSecurityLink);
  }, [guest]);
  // Новый раздел начинается с заголовка, а не с прокрутки предыдущей вкладки.
  useLayoutEffect(() => {
    if (panel.current) panel.current.scrollTop = 0;
  }, [activeSection, mobileSectionOpen, securityVisit]);
  useEffect(
    () => setName(user?.displayName || ""),
    [user?.id, user?.displayName],
  );
  useEffect(() => setBio(user?.bio ?? ""), [user?.id, user?.bio]);
  useEffect(() => {
    const media = window.matchMedia?.("(max-width: 767px)");
    if (!media) return;
    /** Меняет расположение вкладок при изменении ширины окна. */
    const update = () => setHorizontalTabs(media.matches);
    media.addEventListener?.("change", update);
    return () => media.removeEventListener?.("change", update);
  }, []);

  /** Переключает доступные вкладки стрелками, Home и End, не меняя адрес фоновой страницы.
   * @args event — клавиатурное событие кнопки; index — позиция текущей вкладки.
   * @return Значение не возвращается; выбранная вкладка получает фокус.
   */
  function changeTab(event: KeyboardEvent<HTMLButtonElement>, index: number) {
    let next = index;
    if (event.key === "ArrowRight" || event.key === "ArrowDown")
      next = (index + 1) % tabs.length;
    else if (event.key === "ArrowLeft" || event.key === "ArrowUp")
      next = (index - 1 + tabs.length) % tabs.length;
    else if (event.key === "Home") next = 0;
    else if (event.key === "End") next = tabs.length - 1;
    else return;
    event.preventDefault();
    setActiveSection(tabs[next].id);
    tabButtons.current[next]?.focus();
  }

  /**
   * Проверяет изменённые поля и сохраняет их в текущем профиле.
   *
   * @param event — Событие отправки формы.
   */
  async function saveProfile(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault();
    if (saving || bioTooLong || (!nameChanged && !bioChanged)) return;
    const value = name.trim();
    if (
      nameChanged &&
      (!value ||
        [...value].length > 100 ||
        /[\u0000-\u001f\u007f]/u.test(value))
    ) {
      setProfileValidation(
        "Укажите имя от 1 до 100 символов без управляющих знаков.",
      );
      setSaved(false);
      return;
    }
    setSaving(true);
    setProfileValidation("");
    setProfileError(undefined);
    setSaved(false);
    try {
      await updateProfile({
        ...(nameChanged ? { displayName: value } : {}),
        ...(bioChanged ? { bio } : {}),
      });
      setSaved(true);
    } catch (error) {
      setProfileError(error);
    } finally {
      setSaving(false);
    }
  }
  return (
    <div
      className={`account-dialog-layout ${mobileSectionOpen ? "account-mobile-section" : "account-mobile-categories"}`}
    >
      <div
        className="account-dialog-tabs"
        role="tablist"
        aria-label="Разделы настроек"
        aria-orientation="vertical"
      >
        {tabs.map(({ id, label, Icon }, index) => (
          <button
            type="button"
            key={id}
            role="tab"
            id={`${prefix}-${id}-tab`}
            aria-controls={`${prefix}-${id}-panel`}
            aria-selected={activeSection === id}
            tabIndex={activeSection === id ? 0 : -1}
            ref={(node) => {
              tabButtons.current[index] = node;
            }}
            onClick={() => {
              setActiveSection(id);
              setMobileSectionOpen(true);
              if (horizontalTabs)
                requestAnimationFrame(() => panel.current?.focus());
            }}
            onKeyDown={(event) => changeTab(event, index)}
          >
            <Icon size={18} aria-hidden="true" />
            <span>{label}</span>
            <ChevronRight
              className="account-tab-chevron"
              size={18}
              aria-hidden="true"
            />
          </button>
        ))}
      </div>
      <div
        className={`account-dialog-panel settings-section-content ${["audio", "video"].includes(activeSection) ? "account-media-panel" : ""}`}
        role="tabpanel"
        id={`${prefix}-${activeSection}-panel`}
        aria-labelledby={`${prefix}-${activeSection}-tab`}
        tabIndex={0}
        ref={panel}
      >
        <button
          className="account-settings-back"
          type="button"
          onClick={() => {
            setMobileSectionOpen(false);
            requestAnimationFrame(() =>
              tabButtons.current[
                tabs.findIndex((tab) => tab.id === activeSection)
              ]?.focus(),
            );
          }}
        >
          <ArrowLeft size={18} aria-hidden="true" /> Все настройки
        </button>
        {activeSection === "profile" && (
          <section
            className="content-card account-card"
            id="profile-settings"
            aria-labelledby="profile-heading"
          >
            <div className="account-settings-section-heading">
              <h2 id="profile-heading">Ваш профиль</h2>
              <p>Как вас видят участники встречи.</p>
            </div>
            <ProfileAvatarEditor key={user?.id} />
            <form onSubmit={(event) => void saveProfile(event)}>
              <label className="field">
                <span>Имя для встреч</span>
                <input
                  autoComplete="name"
                  value={name}
                  onChange={(event) => {
                    setName(event.target.value);
                    setSaved(false);
                    setProfileValidation("");
                  }}
                  required={nameChanged}
                  readOnly={managed || saving}
                  aria-describedby="profile-name-hint"
                />
              </label>
              <p id="profile-name-hint" className="field-hint">
                {managed
                  ? "Имя обновляется из каталога вашей организации."
                  : "От 1 до 100 символов."}
              </p>
              <label className="field">
                <span>О себе</span>
                <textarea
                  rows={4}
                  value={bio}
                  readOnly={saving}
                  aria-describedby={`${prefix}-profile-bio-hint`}
                  aria-invalid={bioTooLong || undefined}
                  onChange={(event) => {
                    setBio(event.target.value);
                    setSaved(false);
                  }}
                />
              </label>
              <p id={`${prefix}-profile-bio-hint`} className="field-hint">
                {bioLength} / {profileBioLimit} символов
                {bioTooLong && ". Сократите текст, чтобы сохранить профиль."}
              </p>
              <label className="field">
                <span>Email</span>
                <input
                  type="email"
                  value={user?.email || ""}
                  readOnly
                  aria-describedby="profile-email-hint"
                />
              </label>
              <p id="profile-email-hint" className="field-hint">
                {managed
                  ? "Email обновляется из каталога вашей организации."
                  : "Адрес используется для входа. Изменение email пока недоступно."}
              </p>
              <ErrorNotice>{profileValidation || null}</ErrorNotice>
              <ErrorNotice error={profileError} />
              {saved && <p role="status">Профиль сохранён.</p>}
              <div className="profile-save-row">
                <Button
                  type="submit"
                  busy={saving}
                  disabled={bioTooLong || (!nameChanged && !bioChanged)}
                >
                  Сохранить профиль
                </Button>
              </div>
            </form>
            <p className="profile-created">
              <CalendarDays size={16} aria-hidden="true" /> Регистрация:{" "}
              {user && formatDate(user.createdAt)}
            </p>
          </section>
        )}
        {activeSection === "accounts" && !guest && <AccountManagement />}
        {(activeSection === "encryption" || activeSection === "devices") &&
          (!horizontalTabs || mobileSectionOpen) &&
          !guest &&
          user && (
            <section aria-labelledby="security-settings-heading">
              <div className="account-settings-section-heading">
                <h2 id="security-settings-heading">
                  {activeSection === "devices"
                    ? "Мои устройства"
                    : "Сквозное шифрование"}
                </h2>
              </div>
              <Suspense fallback={<p role="status">Загрузка…</p>}>
                <EncryptionPanel
                  key={user.id + activeSection + securityVisit}
                  userId={user.id}
                  section={activeSection}
                  onOpenEncryption={() => {
                    setActiveSection("encryption");
                    requestAnimationFrame(() => panel.current?.focus());
                  }}
                />
              </Suspense>
            </section>
          )}
        {activeSection === "audio" && <AudioSettings />}
        {activeSection === "video" && <VideoSettings />}
        {activeSection === "notifications" && (
          <IntegrationsSettings notificationsOnly />
        )}
        {activeSection === "appearance" && (
          <div className="appearance-settings" id="appearance-settings">
            <div className="account-settings-section-heading">
              <h2>Оформление</h2>
              <p>Настройте {PRODUCT_NAME} под себя</p>
            </div>
            <fieldset className="appearance-theme-block">
              <legend>Тема</legend>
              <div className="appearance-theme-options">
                {(["light", "dark"] as const).map((theme) => (
                  <label
                    key={theme}
                    className={`appearance-theme-option ${appearance.theme === theme ? "appearance-theme-selected" : ""}`}
                  >
                    <span
                      className={`appearance-theme-preview appearance-preview-${theme}`}
                      aria-hidden="true"
                    >
                      <span />
                      <span />
                      <span />
                    </span>
                    <span className="appearance-theme-name">
                      {theme === "light" ? (
                        <Sun size={18} aria-hidden="true" />
                      ) : (
                        <Moon size={18} aria-hidden="true" />
                      )}
                      {theme === "light" ? "Светлая тема" : "Тёмная тема"}
                    </span>
                    <input
                      type="radio"
                      name={`${prefix}-theme`}
                      value={theme}
                      checked={appearance.theme === theme}
                      onChange={() => appearance.setTheme(theme)}
                    />
                  </label>
                ))}
              </div>
            </fieldset>
            <section
              className="appearance-text-block"
              aria-labelledby={`${prefix}-text-heading`}
            >
              <h2 id={`${prefix}-text-heading`}>Внешний вид</h2>
              <label className="field appearance-text-size">
                <span>Размер текста</span>
                <select
                  value={appearance.textSize}
                  onChange={(event) => {
                    const value = Number(event.target.value) as TextSize;
                    if (TEXT_SIZE_OPTIONS.includes(value))
                      appearance.setTextSize(value);
                  }}
                >
                  {TEXT_SIZE_OPTIONS.map((value) => (
                    <option key={value} value={value}>
                      {value}%{value === 100 ? " (по умолчанию)" : ""}
                    </option>
                  ))}
                </select>
              </label>
            </section>
            {appearance.persistenceError && (
              <p role="status">
                Браузер не разрешил сохранить настройки. Оформление действует до
                перезагрузки страницы.
              </p>
            )}
          </div>
        )}
      </div>
    </div>
  );
}
