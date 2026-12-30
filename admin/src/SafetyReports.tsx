import { useState } from "react";
import { Link } from "react-router";
import { api } from "./api";
import { EmptyState, ErrorState, Pagination, Panel, Skeleton, Table } from "./components";
import { date } from "./format";
import { useList } from "./hooks";

type SafetyReport = {
  id: string;
  reporterName: string;
  reporterUserId: string;
  targetName: string;
  targetUserId: string;
  conferenceId: string | null;
  messageId: string | null;
  messagePreview: string | null;
  reason: string;
  createdAt: string;
  reviewedAt: string | null;
};

/** Показывает жалобы пользователей на нарушения. */
export function SafetyReports() {
  const list = useList<SafetyReport>("safety-reports");
  const [reviewing, setReviewing] = useState<string | null>(null);
  const [error, setError] = useState("");
  const reviewed = list.status === "reviewed";

  /**
   * Отмечает жалобу как рассмотренную.
   *
   * @param report — Выбранная жалоба пользователя.
   */
  async function review(report: SafetyReport) {
    setReviewing(report.id);
    setError("");
    try {
      await api<void>(`/safety-reports/${report.id}`, {
        method: "PATCH",
        body: { reviewed: true },
      });
      await list.refetch();
    } catch (failure) {
      setError(failure instanceof Error ? failure.message : "Не удалось отметить жалобу.");
    } finally {
      setReviewing(null);
    }
  }

  return (
    <Panel
      title="Жалобы в чатах"
      subtitle="Проверьте жалобу и при необходимости ограничьте доступ автора нарушения."
      actions={
        <select
          aria-label="Статус жалобы"
          value={reviewed ? "reviewed" : "pending"}
          onChange={(event) => {
            setError("");
            list.setStatus(event.target.value);
          }}
        >
          <option value="pending">Ожидают рассмотрения</option>
          <option value="reviewed">Рассмотрены</option>
        </select>
      }
    >
      {list.isPending ? (
        <Skeleton />
      ) : list.isError ? (
        <ErrorState error={list.error} retry={() => void list.refetch()} />
      ) : list.data?.items.length ? (
        <>
          <Table headings={["Получена", "Отправитель жалобы", "Пользователь", "Жалоба", ""]}>
            {list.data.items.map((report) => (
              <tr key={report.id}>
                <td>{date(report.createdAt)}</td>
                <td>
                  <div>{report.reporterName || "Без имени"}</div>
                  <small>{report.reporterUserId}</small>
                </td>
                <td>
                  <div>{report.targetName || "Без имени"}</div>
                  <small>{report.targetUserId}</small>
                </td>
                <td style={{ overflowWrap: "anywhere", whiteSpace: "pre-wrap" }}>
                  <small>{report.conferenceId ? "Чат встречи" : "Личный или групповой чат"}</small>
                  <div><strong>{report.reason}</strong></div>
                  {report.messageId && (
                    <details>
                      <summary>Сообщение</summary>
                      {report.messagePreview || "Текст недоступен"}
                    </details>
                  )}
                </td>
                <td>
                  {report.reviewedAt ? (
                    <span>{date(report.reviewedAt)}</span>
                  ) : (
                    <button
                      type="button"
                      className="button"
                      disabled={reviewing !== null || list.isFetching}
                      onClick={() => void review(report)}
                    >
                      {reviewing === report.id ? "Сохраняем…" : "Отметить рассмотренной"}
                    </button>
                  )}
                </td>
              </tr>
            ))}
          </Table>
          <Pagination {...list} total={list.data.total} />
          <Link to="/users" className="button">Управлять пользователями</Link>
        </>
      ) : (
        <EmptyState
          title={reviewed ? "Рассмотренных жалоб пока нет" : "Новых жалоб нет"}
          message={reviewed ? "Здесь появятся рассмотренные жалобы." : "Жалобы пользователей появятся здесь."}
        />
      )}
      {error && <p role="alert">{error}</p>}
    </Panel>
  );
}
