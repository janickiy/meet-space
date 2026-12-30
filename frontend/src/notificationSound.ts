import toneURL from "./assets/device-tone.wav";
import {
  readDevicePreferences,
  subscribeDevicePreferences,
} from "./prejoinDevices";

/**
 * Один многократно используемый проигрыватель для каждого потока учётной записи; микрофон и push-уведомления браузера не запрашиваются.
 *
 * @param userId — Идентификатор пользователя.
 */
export function createNotificationSound(userId: string) {
  const audio = new Audio(toneURL);
  audio.preload = "auto";
  audio.volume = readDevicePreferences(userId).signalVolume;
  let disposed = false;
  let unlocked = false;
  let priming: Promise<void> | undefined;
  let lastPlayedAt = 0;
  const seen = new Set<string>();
  const claimKey = `meet.notification-sound.v1:${userId}`;

  // При воспроизведении по инициативе пользователя без звука этот же элемент разблокируется,
  // когда браузеру требуется взаимодействие.  Старые уведомления никогда не помещаются в
  // очередь для последующего нажатия.
  /** Подготавливает звук после пользовательского жеста. */
  const prime = () => {
    if (
      disposed ||
      unlocked ||
      priming ||
      !readDevicePreferences(userId).notificationSounds
    )
      return;
    audio.muted = true;
    priming = audio
      .play()
      .then(() => {
        if (disposed) return;
        audio.pause();
        audio.currentTime = 0;
        unlocked = true;
      })
      .catch(() => {})
      .finally(() => {
        audio.muted = false;
        priming = undefined;
      });
  };
  window.addEventListener("pointerdown", prime);
  window.addEventListener("keydown", prime);
  const unsubscribe = subscribeDevicePreferences(userId, (preferences) => {
    audio.volume = preferences.signalVolume;
    if (!preferences.notificationSounds) audio.pause();
  });

  /**
   * Регистрирует идентификатор для защиты от повторного сигнала.
   *
   * @param id — Идентификатор уведомления.
   */
  const claim = (id: string) => {
    if (seen.has(id)) return false;
    seen.add(id);
    if (seen.size > 128) seen.delete(seen.values().next().value!);
    try {
      const raw: unknown = JSON.parse(localStorage.getItem(claimKey) || "[]");
      const recent = (Array.isArray(raw) ? raw : []).filter(
        (item): item is { id: string; at: number } =>
          !!item &&
          typeof item.id === "string" &&
          typeof item.at === "number" &&
          item.at > Date.now() - 120000,
      );
      if (recent.some((item) => item.id === id)) return false;
      localStorage.setItem(
        claimKey,
        JSON.stringify([...recent.slice(-127), { id, at: Date.now() }]),
      );
    } catch {
      // Окно идентификации для каждого потока по-прежнему работает при отключённом приватном
      // хранилище.
    }
    return true;
  };
  /**
   * Воспроизводит сигнал выбранного уведомления.
   *
   * @param id — Идентификатор уведомления.
   */
  const play = async (id: string) => {
    let preferences = readDevicePreferences(userId);
    if (disposed || !preferences.notificationSounds || !claim(id)) return;
    // Объединять пакеты в один мягкий сигнал; все уведомления остаются в ленте.
    if (Date.now() - lastPlayedAt < 1000) return;
    lastPlayedAt = Date.now();
    if (priming) await priming;
    preferences = readDevicePreferences(userId);
    if (disposed || !preferences.notificationSounds) return;
    if ("setSinkId" in audio) {
      try {
        await audio.setSinkId(preferences.notificationOutputId);
      } catch {
        // Недоступное сохранённое устройство не должно прерывать отправку уведомлений.
        try {
          await audio.setSinkId("");
        } catch {}
      }
    }
    preferences = readDevicePreferences(userId);
    if (disposed || !preferences.notificationSounds) return;
    audio.volume = preferences.signalVolume;
    audio.currentTime = 0;
    await audio.play().catch(() => {});
  };
  return {
    /**
     * Обрабатывает поступившее уведомление без дублирования сигнала.
     *
     * @param id — Идентификатор уведомления.
     */
    notify(id: string) {
      if (!id || id.length > 128 || disposed) return;
      // Сериализация утверждений предотвращает одновременное срабатывание одного и того же
      // события SSE на нескольких вкладках.
      const pending = navigator.locks
        ? navigator.locks.request(claimKey, () => play(id))
        : play(id);
      void pending.catch(() => {});
    },
    /** Освобождает ресурсы звуковых уведомлений. */
    dispose() {
      disposed = true;
      window.removeEventListener("pointerdown", prime);
      window.removeEventListener("keydown", prime);
      unsubscribe();
      audio.pause();
      audio.removeAttribute("src");
      audio.load();
    },
  };
}
