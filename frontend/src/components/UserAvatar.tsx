import { useEffect, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { useAuth } from "../auth";
import { api, ApiError } from "../api";
import { initials } from "../utils";
import { loadPrivateImage } from "../groupAvatarLoader";
import "./avatar.css";

/**
 * Показывает фото с авторизацией или инициалы и освобождает временный URL.
 *
 * @param id — Идентификатор пользователя.
 * @param name — Отображаемое имя пользователя.
 * @param version — Версия сеанса авторизации.
 * @param className — Дополнительные классы оформления.
 */
export function UserAvatar({
  id,
  name,
  version,
  className = "avatar",
}: {
  id?: string;
  name: string;
  version?: string | null;
  className?: string;
}) {
  const { user } = useAuth();
  const [url, setURL] = useState<string>();
  const avatar = useQuery({
    queryKey: ["user-avatar", user?.id, id, version],
    enabled: !!id && !!user && !user.guestConferenceId,
    /**
     * Загружает изображение профиля для аватара.
     *
     * @param signal — Сигнал отмены операции.
     */
    queryFn: async ({ signal }) => {
      try {
        return await loadPrivateImage(
          () => api.userAvatar(id!, signal),
          signal,
        );
      } catch (error) {
        if (error instanceof ApiError && error.status === 404) return null;
        throw error;
      }
    },
    retry: false,
    staleTime: 60_000,
    gcTime: 60_000,
  });
  useEffect(() => {
    setURL(undefined);
    if (!avatar.data || avatar.isError) return;
    const url = URL.createObjectURL(avatar.data);
    setURL(url);
    return () => URL.revokeObjectURL(url);
  }, [avatar.data, avatar.isError, user?.id, id]);
  return (
    <span className={`user-avatar ${className}`} aria-hidden="true">
      {url ? <img src={url} alt="" /> : initials(name)}
    </span>
  );
}
