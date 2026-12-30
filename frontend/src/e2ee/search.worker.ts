// An ephemeral, local index for this search only. Never persist search terms.
/**
 * Обрабатывает поисковый запрос по локальным сообщениям.
 *
 * @param data — Искомый текст и данные истории переписки.
 */
self.onmessage = ({
  data,
}: {
  data: { query: string; rows: { id: string; text: string }[] };
}) => {
  const needle = data.query.toLocaleLowerCase();
  const matches = data.rows.filter((row) =>
    row.text.toLocaleLowerCase().includes(needle),
  );
  self.postMessage(matches.map((row) => row.id));
};
