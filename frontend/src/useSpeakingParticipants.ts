import { useEffect, useRef, useState } from "react";
import {
  type AudioActivityMode,
  AudioActivityMonitor,
  type AudioActivitySource,
} from "./audioActivity";

const nobodySpeaking: ReadonlyMap<string, number> = new Map();

/**
 * useSpeakingParticipants связывает общий детектор аудио с плитками React.
 * Обновления состава не пересоздают контекст; выход закрывает все ресурсы наблюдения.
 * @args sources — существующие микрофонные потоки; enabled — доступна ли медиасвязь.
 *   - mode — режим индикации для звонка или конференции.
 *
 * @return Громкость 0–1 или постоянная единица в режиме speaking. В тишине ключ отсутствует.
 */
export function useSpeakingParticipants(
  sources: AudioActivitySource[],
  enabled: boolean,
  mode: AudioActivityMode = "level",
) {
  const [speaking, setSpeaking] =
    useState<ReadonlyMap<string, number>>(nobodySpeaking);
  const monitor = useRef<AudioActivityMonitor | null>(null);
  useEffect(() => {
    const current = new AudioActivityMonitor(setSpeaking, mode);
    monitor.current = current;
    return () => {
      monitor.current = null;
      current.stop();
    };
  }, [mode]);
  // Входной массив может меняться при каждой перерисовке; наблюдатель сравнивает
  // дорожки по ссылке: неизменённые источники не перепривязываются и не замеряются повторно.
  useEffect(() => {
    monitor.current?.setSources(enabled ? sources : []);
  });
  return enabled ? speaking : nobodySpeaking;
}
