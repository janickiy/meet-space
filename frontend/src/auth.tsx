import {
  Fragment,
  createContext,
  useCallback,
  useContext,
  useEffect,
  useRef,
  useState,
} from "react";
import type { ReactNode } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { api, ApiError, configureAuth, isAccountBlocked } from "./api";
import type {
  User,
  LoginResponse,
  Item,
  Participant,
  ProfileUpdate,
} from "./types";
import {
  ACCOUNT_CHANGE_KEY,
  accessTokenTTLSeconds,
  announceAccount,
  selectedAccountID,
  clearLogoutMarker,
  hasLogoutMarker,
  LOGOUT_KEY,
  markLogout,
  readSession,
  saveSession,
} from "./utils";
import type { Session } from "./utils";

interface Auth {
  user: User | null;
  loading: boolean;
  expired: boolean;
  blocked: boolean;
  startupError: boolean;
  loginQR: (
    exchange: (signal: AbortSignal) => Promise<LoginResponse>,
  ) => Promise<void>;
  login: (email: string, password: string) => Promise<void>;
  switchAccount: (id: string) => Promise<void>;
  deleteAccount: (password: string) => Promise<void>;
  updateProfile: (profile: ProfileUpdate) => Promise<User>;
  updateAvatar: (file: File | null, signal: AbortSignal) => Promise<User>;
  enterGuest: (
    code: string,
    displayName: string,
  ) => Promise<LoginResponse & Item<Participant>>;
  logout: () => Promise<void>;
  retry: () => void;
}

const Context = createContext<Auth | null>(null);
const RENEW_BEFORE_MS = 60_000;
const RETRY_MS = 30_000;

/**
 * Учетная запись сохраняется на сервере; истекающий срок действия JWT ограничивает срок действия только одного токена доступа.
 *
 * @param children — Вложенное содержимое компонента.
 */
export function AuthProvider({ children }: { children: ReactNode }) {
  const client = useQueryClient();
  const [session, setSession] = useState<Session | null>(readSession);
  const sessionRef = useRef(session);
  const [user, setUser] = useState<User | null>(session?.user ?? null);
  const userRef = useRef(user);
  const [loading, setLoading] = useState(true);
  const [expired, setExpired] = useState(false);
  const [blocked, setBlocked] = useState(false);
  const [startupError, setStartupError] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const generation = useRef(0);
  // Выход из аккаунта запрещает восстановление его cookie, но не отменяет
  // отдельно выданный гостевой токен. Сервер подтвердит его через auth/me.
  const accountRestoreBlocked = useRef(hasLogoutMarker());
  const loggedOut = useRef(
    accountRestoreBlocked.current && !session?.user?.guestConferenceId,
  );
  const renewal = useRef<Promise<boolean> | null>(null);
  const renewalController = useRef<AbortController | null>(null);
  const identityController = useRef<AbortController | null>(null);
  const validationController = useRef<AbortController | null>(null);
  const restoreAllowed = useRef(true);
  const migrationNeeded = useRef(!!session);
  const startupComplete = useRef(false);
  const renewRef = useRef<(usedToken?: string) => Promise<boolean>>(
    async () => false,
  );

  /**
   * Очищает локальный сеанс и отмечает истечение авторизации.
   *
   * @param isExpired — Истёк ли срок действия сеанса.
   */
  const clear = useCallback(
    (isExpired = false) => {
      sessionRef.current = null;
      userRef.current = null;
      restoreAllowed.current = false;
      startupComplete.current = true;
      configureAuth(null);
      saveSession(null);
      void client.cancelQueries();
      client.clear();
      setSession(null);
      setUser(null);
      setLoading(false);
      setStartupError(false);
      setExpired(isExpired);
    },
    [client],
  );

  /**
   * Завершает заблокированный сеанс, если токен ещё актуален.
   *
   * @param usedToken — Токен, с которым отправлялся запрос.
   */
  const rejectBlocked = useCallback(
    (usedToken?: string) => {
      if (usedToken && sessionRef.current?.token !== usedToken) return;
      accountRestoreBlocked.current = true;
      loggedOut.current = true;
      generation.current++;
      renewalController.current?.abort();
      identityController.current?.abort();
      validationController.current?.abort();
      renewal.current = null;
      markLogout();
      clear();
      setBlocked(true);
    },
    [clear],
  );

  /**
   * При обновлении не сбрасываются запросы, загрузка или подключенная конференция.
   *
   * @param result — Данные авторизации из ответа сервера.
   * @param expected — Версия сеанса на момент отправки запроса.
   */
  const applySession = useCallback(
    (result: LoginResponse, expected: number) => {
      if (generation.current !== expected || loggedOut.current) return false;
      if (
        !result.accessToken ||
        !result.user?.id ||
        !Number.isFinite(result.expiresIn) ||
        result.expiresIn <= 0
      )
        throw new ApiError(502, "Сервер вернул некорректный ответ.");
      const next: Session = {
        token: result.accessToken,
        expiresAt:
          Date.now() +
          Math.min(result.expiresIn, accessTokenTTLSeconds(result.user)) * 1000,
        user: result.user,
      };
      sessionRef.current = next;
      userRef.current = result.user;
      restoreAllowed.current = true;
      migrationNeeded.current = false;
      configureAuth(next.token);
      saveSession(next);
      setSession(next);
      setUser(result.user);
      setExpired(false);
      setBlocked(false);
      setStartupError(false);
      return true;
    },
    [],
  );

  /**
   * Обновляет истекающий сеанс с учётом параллельных запросов.
   *
   * @param usedToken — Токен, с которым отправлялся запрос.
   */
  const renew = useCallback(
    (usedToken?: string): Promise<boolean> => {
      if (loggedOut.current) return Promise.resolve(false);
      if (usedToken && sessionRef.current?.token !== usedToken)
        return Promise.resolve(!!sessionRef.current);
      if (userRef.current?.guestConferenceId) {
        clear(true);
        return Promise.resolve(false);
      }
      if (accountRestoreBlocked.current) return Promise.resolve(false);
      if (renewal.current) return renewal.current;
      const expected = generation.current;
      const controller = new AbortController();
      renewalController.current = controller;
      const current = sessionRef.current;
      const response =
        migrationNeeded.current &&
        userRef.current &&
        current &&
        current.expiresAt > Date.now()
          ? api.establishSession(controller.signal).catch((error: unknown) => {
              if (error instanceof ApiError && error.status === 401)
                return api.refreshSession(
                  controller.signal,
                  current?.user?.id || selectedAccountID(),
                );
              throw error;
            })
          : api.refreshSession(
              controller.signal,
              current?.user?.id || selectedAccountID(),
            );
      const pending = response
        .then((result) => applySession(result, expected))
        .catch((error: unknown) => {
          if (controller.signal.aborted || generation.current !== expected)
            return false;
          if (isAccountBlocked(error)) {
            rejectBlocked(current?.token);
          } else if (error instanceof ApiError && error.status === 401) {
            clear(!!sessionRef.current);
          } else if (!userRef.current) {
            setStartupError(true);
          }
          // Сбой при передаче данных не может привести к аннулированию учетной записи или ее
          // кэшированного токена.
          return false;
        })
        .finally(() => {
          if (renewal.current === pending) renewal.current = null;
          if (renewalController.current === controller)
            renewalController.current = null;
        });
      renewal.current = pending;
      return pending;
    },
    [applySession, clear, rejectBlocked],
  );
  renewRef.current = renew;

  useEffect(() => {
    const expected = generation.current;
    const controller = new AbortController();
    configureAuth(sessionRef.current?.token ?? null, (usedToken, reason) => {
      if (reason === "blocked") {
        rejectBlocked(usedToken);
        return false;
      }
      return renewRef.current(usedToken);
    });
    /** Восстанавливает учётную запись при запуске приложения. */
    const start = async () => {
      if (!userRef.current) setLoading(true);
      setStartupError(false);
      if (loggedOut.current) {
        clear();
        // При повторном выходе из системы в автономном режиме не следует пытаться восстановить
        // cookie-файл.
        await api.logout(null, selectedAccountID()).catch(() => {});
        return;
      }
      const cached = sessionRef.current;
      if (cached && cached.expiresAt > Date.now()) {
        try {
          const result = await api.me(controller.signal);
          if (controller.signal.aborted || generation.current !== expected)
            return;
          // Признак гостя в кеше не даёт права восстановить старый аккаунт:
          // исключение действует только для подтверждённой сервером гостевой сессии.
          if (accountRestoreBlocked.current && !result.user.guestConferenceId) {
            loggedOut.current = true;
            clear();
            await api.logout(null, selectedAccountID()).catch(() => {});
            return;
          }
          userRef.current = result.user;
          setUser(result.user);
          if (result.user.guestConferenceId) {
            const next = { ...cached, user: result.user };
            sessionRef.current = next;
            saveSession(next);
            setSession(next);
          } else {
            // Переносите данные пользователей, которые вошли в систему до появления постоянных
            // cookie-файлов.
            const account = await api.establishSession(controller.signal);
            applySession(account, expected);
          }
        } catch (error) {
          if (controller.signal.aborted || generation.current !== expected)
            return;
          if (isAccountBlocked(error)) {
            rejectBlocked(cached.token);
          } else if (error instanceof ApiError && error.status === 401) {
            // Отозванный гостевой токен означает завершённую сессию,
            // а не недоступность сервера и не повод восстанавливать аккаунт.
            if (restoreAllowed.current) await renewRef.current();
          } else if (!userRef.current) setStartupError(true);
        }
      } else {
        await renewRef.current();
      }
    };
    void start().finally(() => {
      if (!controller.signal.aborted && generation.current === expected) {
        startupComplete.current = true;
        setLoading(false);
      }
    });
    return () => controller.abort();
  }, [attempt, applySession, clear, rejectBlocked]);

  useEffect(() => {
    /** Проверяет действительность активного сеанса. */
    const check = async () => {
      const current = sessionRef.current;
      if (
        !startupComplete.current ||
        !current ||
        loggedOut.current ||
        identityController.current ||
        validationController.current
      )
        return;
      const expected = generation.current;
      const controller = new AbortController();
      validationController.current = controller;
      try {
        await api.me(controller.signal);
      } catch (error) {
        if (
          controller.signal.aborted ||
          generation.current !== expected ||
          sessionRef.current?.token !== current.token
        )
          return;
        if (isAccountBlocked(error)) rejectBlocked(current.token);
        // Expired/revoked sessions use the existing 401 recovery path. Network failures and other 403s preserve the account.
      } finally {
        if (validationController.current === controller)
          validationController.current = null;
      }
    };
    /** Запускает проверку при возвращении на вкладку. */
    const onVisibility = () => {
      if (document.visibilityState === "visible") void check();
    };
    /** Запрашивает внеплановую проверку сеанса. */
    const onCheck = () => {
      void check();
    };
    const interval = window.setInterval(onCheck, RETRY_MS);
    window.addEventListener("focus", onCheck);
    window.addEventListener("online", onCheck);
    document.addEventListener("visibilitychange", onVisibility);
    return () => {
      window.clearInterval(interval);
      window.removeEventListener("focus", onCheck);
      window.removeEventListener("online", onCheck);
      document.removeEventListener("visibilitychange", onVisibility);
      validationController.current?.abort();
      validationController.current = null;
    };
  }, [user?.id, rejectBlocked]);

  useEffect(() => {
    /** Сверяет локальный сеанс с состоянием других вкладок. */
    const check = () => {
      if (!startupComplete.current) return;
      if (loggedOut.current) {
        if (hasLogoutMarker())
          void api.logout(null, selectedAccountID()).catch(() => {});
        return;
      }
      const current = sessionRef.current;
      if (userRef.current?.guestConferenceId) {
        if (current && current.expiresAt <= Date.now()) clear(true);
        return;
      }
      if (
        restoreAllowed.current &&
        (migrationNeeded.current ||
          !current ||
          current.expiresAt <= Date.now() + RENEW_BEFORE_MS)
      )
        void renewRef.current();
    };
    /** Сверяет выбранный аккаунт при возврате на вкладку. */
    const onVisibility = () => {
      if (document.visibilityState === "visible") check();
    };
    /**
     * Реагирует на выход или смену аккаунта в другой вкладке.
     *
     * @param event — Событие изменения хранилища в другой вкладке.
     */
    const onStorage = (event: StorageEvent) => {
      if (event.key === ACCOUNT_CHANGE_KEY && event.newValue !== null) {
        generation.current++;
        renewalController.current?.abort();
        identityController.current?.abort();
        clear();
        window.location.replace("/");
        return;
      }
      if (event.key !== LOGOUT_KEY || event.newValue === null) return;
      accountRestoreBlocked.current = true;
      loggedOut.current = true;
      generation.current++;
      renewalController.current?.abort();
      identityController.current?.abort();
      validationController.current?.abort();
      renewal.current = null;
      clear();
    };
    const interval = window.setInterval(check, RETRY_MS);
    window.addEventListener("focus", check);
    window.addEventListener("online", check);
    window.addEventListener("storage", onStorage);
    document.addEventListener("visibilitychange", onVisibility);
    return () => {
      window.clearInterval(interval);
      window.removeEventListener("focus", check);
      window.removeEventListener("online", check);
      window.removeEventListener("storage", onStorage);
      document.removeEventListener("visibilitychange", onVisibility);
    };
  }, [clear]);

  useEffect(() => {
    if (!session) return;
    const isGuest = !!session.user?.guestConferenceId;
    const timer = window.setTimeout(
      () => {
        if (!startupComplete.current) return;
        if (
          sessionRef.current?.token !== session.token ||
          sessionRef.current.expiresAt !== session.expiresAt
        )
          return;
        if (isGuest) clear(true);
        else void renewRef.current();
      },
      Math.max(
        0,
        session.expiresAt - Date.now() - (isGuest ? 0 : RENEW_BEFORE_MS),
      ),
    );
    return () => window.clearTimeout(timer);
  }, [session, clear]);

  useEffect(
    () => () => {
      generation.current++;
      renewalController.current?.abort();
      identityController.current?.abort();
      renewal.current = null;
    },
    [],
  );

  /** Принимает новую личность только пока запрос принадлежит текущему поколению.
   * @args result — подтверждённая сервером сессия; expected — поколение запроса входа.
   * @return Принята ли сессия; false запрещает вызывающему коду применять старый ответ.
   */
  async function acceptSession(
    result: LoginResponse,
    expected: number,
  ): Promise<boolean> {
    if (generation.current !== expected) return false;
    await client.cancelQueries();
    if (generation.current !== expected) return false;
    client.clear();
    // При смене учетной записи все повторные попытки, связанные с предыдущей учетной записью,
    // блокируются.
    configureAuth(null);
    loggedOut.current = false;
    if (!result.user.guestConferenceId) {
      accountRestoreBlocked.current = false;
      clearLogoutMarker();
    }
    if (!applySession(result, expected)) return false;
    startupComplete.current = true;
    setLoading(false);
    return true;
  }

  /**
   * Авторизует пользователя по паролю.
   *
   * @param email — Почтовый адрес пользователя.
   * @param password — Пароль из формы пользователя.
   */
  function login(email: string, password: string) {
    return loginQR((signal) => api.login(email, password, signal));
  }

  /**
   * Принимает сеанс после обмена данными по QR-коду.
   *
   * @param exchange — Операция обмена подтверждения на сеанс.
   */
  async function loginQR(
    exchange: (signal: AbortSignal) => Promise<LoginResponse>,
  ) {
    const expected = ++generation.current;
    identityController.current?.abort();
    const controller = new AbortController();
    identityController.current = controller;
    renewalController.current?.abort();
    renewal.current = null;
    try {
      const result = await exchange(controller.signal);
      if (await acceptSession(result, expected))
        announceAccount(result.user.id);
    } finally {
      if (identityController.current === controller)
        identityController.current = null;
      if (generation.current === expected) setLoading(false);
    }
  }

  /**
   * Переключает рабочее пространство на другой аккаунт.
   *
   * @param id — Идентификатор пользователя.
   */
  async function switchAccount(id: string) {
    const expected = ++generation.current;
    identityController.current?.abort();
    renewalController.current?.abort();
    renewal.current = null;
    const controller = new AbortController();
    identityController.current = controller;
    try {
      const result = await api.switchAccount(id, controller.signal);
      if (await acceptSession(result, expected))
        announceAccount(result.user.id);
    } finally {
      if (identityController.current === controller)
        identityController.current = null;
    }
  }

  /**
   * Удаляет текущий аккаунт с подтверждением паролем.
   *
   * @param password — Пароль из формы пользователя.
   */
  async function deleteAccount(password: string) {
    const removed = sessionRef.current?.user?.id;
    await api.deleteAccount(password);
    if (removed)
      void import("./e2ee/vault")
        .then(({ withVault }) =>
          withVault(removed, async (vault) =>
            vault.save({}, await vault.list("")),
          ),
        )
        .catch(() => {});
    // Удаление уже завершено.  При неудачном переключении система не должна его
    // восстанавливать.
    try {
      const remaining = await api.accounts();
      if (remaining.items[0]) {
        await switchAccount(remaining.items[0].id);
        return;
      }
    } catch {
      /* При выходе из системы все незавершенные ответы также блокируются. */
    }
    await logout();
    announceAccount(null);
  }

  /**
   * Открывает гостевой сеанс по приглашению.
   *
   * @param code — Код приглашения на встречу.
   * @param displayName — Имя, видимое другим участникам.
   */
  async function enterGuest(code: string, displayName: string) {
    const expected = ++generation.current;
    identityController.current?.abort();
    const controller = new AbortController();
    identityController.current = controller;
    renewalController.current?.abort();
    renewal.current = null;
    try {
      const result = await api.joinGuest(code, displayName, controller.signal);
      const accepted = await acceptSession(result, expected);
      if (!accepted || generation.current !== expected)
        throw new ApiError(
          409,
          "Сессия изменилась. Повторите подключение к встрече.",
        );
      return result;
    } finally {
      if (identityController.current === controller)
        identityController.current = null;
    }
  }

  /**
   * Сохраняет новые данные профиля.
   *
   * @param profile — Изменения профиля пользователя.
   */
  async function updateProfile(profile: ProfileUpdate): Promise<User> {
    const expected = generation.current;
    if (!sessionRef.current?.token)
      throw new ApiError(401, "Войдите в аккаунт.");
    const result = await api.updateProfile(profile);
    if (generation.current !== expected || !sessionRef.current)
      throw new ApiError(409, "Сессия изменилась. Повторите действие.");
    userRef.current = result.user;
    setUser(result.user);
    const next = { ...sessionRef.current, user: result.user };
    sessionRef.current = next;
    saveSession(next);
    setSession(next);
    return result.user;
  }

  /**
   * Заменяет или удаляет аватар, отклоняя ответ после смены аккаунта.
   *
   * @param file — Новая фотография или отсутствие файла для удаления.
   * @param signal — Сигнал отмены операции.
   */
  async function updateAvatar(
    file: File | null,
    signal: AbortSignal,
  ): Promise<User> {
    const expected = generation.current;
    if (!sessionRef.current?.token)
      throw new ApiError(401, "Войдите в аккаунт.");
    const result = file
      ? await api.putProfileAvatar(file, signal)
      : await api.deleteProfileAvatar(signal);
    if (generation.current !== expected || !sessionRef.current)
      throw new ApiError(409, "Сессия изменилась. Повторите действие.");
    const next = { ...sessionRef.current, user: result.user };
    userRef.current = result.user;
    sessionRef.current = next;
    saveSession(next);
    setSession(next);
    setUser(result.user);
    void client.invalidateQueries({
      queryKey: ["user-avatar", result.user.id, result.user.id],
    });
    void client.invalidateQueries({
      queryKey: ["browser-accounts", result.user.id],
    });
    return result.user;
  }

  /** Завершает текущий сеанс. */
  async function logout() {
    const token = sessionRef.current?.token ?? null;
    const id = sessionRef.current?.user?.id;
    accountRestoreBlocked.current = true;
    loggedOut.current = true;
    generation.current++;
    renewalController.current?.abort();
    identityController.current?.abort();
    renewal.current = null;
    markLogout();
    clear();
    // «Надгробие» сохраняется после неудачного запроса и перезапуска браузера.
    await api.logout(token, id).catch(() => {});
  }

  const accountId =
    !loading &&
    !startupError &&
    !blocked &&
    !expired &&
    !user?.guestConferenceId
      ? user?.id
      : undefined;
  useEffect(() => {
    if (!accountId) return;
    const controller = new AbortController();
    void import("./e2ee/bootstrap")
      .then(({ maintainDevices }) => {
        if (!controller.signal.aborted)
          maintainDevices(client, accountId, controller.signal);
      })
      .catch(() => {
        if (!controller.signal.aborted)
          client.setQueryData(["e2ee-state", accountId], "error");
      });
    return () => controller.abort();
  }, [client, accountId]);

  return (
    <Context.Provider
      value={{
        user,
        loading,
        expired,
        blocked,
        startupError,
        login,
        loginQR,
        updateProfile,
        updateAvatar,
        switchAccount,
        deleteAccount,
        enterGuest,
        logout,
        /** Повторяет начальную загрузку авторизации. */
        retry: () => setAttempt((value) => value + 1),
      }}
    >
      <Fragment key={user?.id || "signed-out"}>{children}</Fragment>
    </Context.Provider>
  );
}

/** Возвращает состояние авторизации и команды сеанса. */
export function useAuth() {
  const value = useContext(Context);
  if (!value) throw new Error("AuthProvider is missing");
  return value;
}
