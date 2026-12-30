import {
  useMutation,
  useQueryClient,
  type InfiniteData,
} from "@tanstack/react-query";
import { api } from "../api";
import { useAuth } from "../auth";
import { recordingDate } from "../recordingPresentation";
import type { ConferenceRecording, Items, OffsetPage } from "../types";
import { Button, ErrorNotice, Modal } from "./ui";

/**
 * Кэшированные артефакты удаляются только после того, как сервер подтвердит удаление из хранилища.
 *
 * @param record — Запись, которую нужно удалить.
 * @param title — Заголовок элемента.
 * @param onClose — Обработчик закрытия.
 */
export function DeleteRecordingDialog({
  record,
  title,
  onClose,
}: {
  record: ConferenceRecording;
  title: string;
  onClose: () => void;
}) {
  const { user } = useAuth();
  const client = useQueryClient();
  const mutation = useMutation({
    /** Отправляет подтверждённый запрос удаления записи. */
    mutationFn: () => api.deleteRecording(record.conferenceId, record.uuid),
    /** Исключает удалённую запись из кэша. */
    onSuccess: async () => {
      const pagesKey = [
        "conference-recording-pages",
        user?.id,
        record.conferenceId,
      ];
      const historyKey = ["history-recording-library", record.conferenceId];
      const listKey = ["recordings", record.conferenceId];
      const keys = [pagesKey, historyKey, listKey];
      await Promise.all(
        keys.map((queryKey) => client.cancelQueries({ queryKey })),
      );
      /**
       * Возвращает страницу списка без удалённой записи.
       *
       * @param page — Полученная страница результатов.
       */
      const withoutRecord = <Page extends Items<ConferenceRecording>>(
        page: Page,
      ): Page => ({
        ...page,
        items: page.items.filter((item) => item.uuid !== record.uuid),
      });
      client.setQueriesData<OffsetPage<ConferenceRecording>>(
        { queryKey: pagesKey },
        (cached) => cached && withoutRecord(cached),
      );
      client.setQueriesData<InfiniteData<Items<ConferenceRecording>>>(
        { queryKey: historyKey },
        (cached) =>
          cached && { ...cached, pages: cached.pages.map(withoutRecord) },
      );
      client.setQueryData<Items<ConferenceRecording>>(
        listKey,
        (cached) => cached && withoutRecord(cached),
      );
      client.removeQueries({
        queryKey: [
          "recording-detail",
          user?.id,
          record.conferenceId,
          record.uuid,
        ],
      });
      for (const queryKey of [
        ...keys,
        ["history", record.conferenceId],
        ["recording-conference-history", user?.id, record.conferenceId],
      ]) {
        // После удаления повторно загружаем смещения, чтобы при разбивке на страницы не
        // пропускалась запись.
        void client.invalidateQueries({ queryKey });
      }
      onClose();
    },
  });
  return (
    <Modal
      title="Удалить запись?"
      onClose={() => {
        if (!mutation.isPending) onClose();
      }}
    >
      <p className="recordings-delete-title">
        {title} · {recordingDate(record)}
      </p>
      <p>
        Запись и её файлы будут удалены из хранилища для всех участников
        встречи. Восстановить их будет невозможно.
      </p>
      <ErrorNotice error={mutation.error} />
      <div className="recordings-delete-buttons">
        <Button
          variant="outline"
          disabled={mutation.isPending}
          onClick={onClose}
        >
          Отмена
        </Button>
        <Button
          variant="danger"
          busy={mutation.isPending}
          onClick={() => mutation.mutate()}
        >
          {mutation.isPending ? "Удаляем…" : "Удалить запись"}
        </Button>
      </div>
    </Modal>
  );
}
