import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router";
import { api } from "../api";
import { Brand, Button, ErrorNotice, Loading } from "./ui";

/**
 * Загружает политику авторизации при необходимости.
 *
 * @param enabled — Включено ли действие.
 */
export function useAuthPolicy(enabled = true) {
  const query = useQuery({
    queryKey: ["auth-providers"],
    /**
     * Запрашивает разрешённые способы авторизации.
     *
     * @param signal — Сигнал отмены операции.
     */
    queryFn: ({ signal }) => api.authProviders(signal),
    enabled,
    staleTime: 0,
    refetchOnMount: "always",
    retry: false,
  });
  const ready = enabled && query.isSuccess && !query.isFetching;
  return {
    ...query,
    ready,
    directoryOnly: ready && query.data.mode === "ldap",
    registrationAllowed: ready && query.data.registrationEnabled,
    recoveryAllowed: ready && query.data.passwordRecoveryEnabled,
  };
}

/**
 * Показывает состояние загрузки правил входа.
 *
 * @param policy — Состояние загрузки правил авторизации.
 */
export function AuthPolicyStatus({
  policy,
}: {
  policy: ReturnType<typeof useAuthPolicy>;
}) {
  return policy.isError ? (
    <div role="status">
      <ErrorNotice>Не удалось загрузить настройки входа.</ErrorNotice>
      <Button variant="secondary" onClick={() => void policy.refetch()}>
        Повторить
      </Button>
    </div>
  ) : (
    <Loading />
  );
}

/**
 * Выводит страницу ожидания или ошибки политики входа.
 *
 * @param policy — Состояние загрузки правил авторизации.
 */
export function AuthPolicyPage({
  policy,
}: {
  policy: ReturnType<typeof useAuthPolicy>;
}) {
  return (
    <div className="auth-page auth-business-page auth-business-success">
      <header className="auth-business-header">
        <Brand />
        <Link className="auth-back" to="/login">
          Войти
        </Link>
      </header>
      <main className="auth-success-layout">
        <section
          className="auth-card registration-success"
          aria-label="Настройки входа"
        >
          <AuthPolicyStatus policy={policy} />
        </section>
      </main>
    </div>
  );
}
