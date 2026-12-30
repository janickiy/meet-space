import assert from "node:assert/strict";
import { afterEach, test } from "node:test";
import { api, configureAuth } from "../src/api.ts";
import { listPageSize, pageLinks } from "../src/listPagination.ts";
import { demoNotificationPage } from "../src/notificationHistory.ts";

const originalFetch = globalThis.fetch;

test("numbered pagination shortens a long list without hiding the current or final page", () => {
  assert.deepEqual(pageLinks(1, 3), [1, 2, 3]);
  assert.deepEqual(pageLinks(1, 10), [1, 2, 3, "after", 10]);
  assert.deepEqual(pageLinks(5, 10), [1, "before", 4, 5, 6, "after", 10]);
  assert.deepEqual(pageLinks(10, 10), [1, "before", 8, 9, 10]);
});
afterEach(() => {
  globalThis.fetch = originalFetch;
  configureAuth(null, () => false);
});

test("notification history requests ten items independently of the unread total", async () => {
  const controller = new AbortController();
  /**
   * Проверяет адрес, размер страницы и параметры загрузки уведомлений.
   *
   * @param input — адрес запроса к API.
   * @param init — параметры HTTP-запроса.
   */
  globalThis.fetch = async (input, init) => {
    const url = new URL(input, "https://synthetic.invalid");
    assert.equal(url.pathname, "/api/v1/notifications");
    assert.equal(url.searchParams.get("limit"), "10");
    assert.equal(url.searchParams.has("cursor"), false);
    assert.equal(url.searchParams.get("offset"), "0");
    assert.equal(init.signal, controller.signal);
    return Response.json({ items: [], total: 98, unreadCount: 79 });
  };
  const page = await api.notificationsPage(0, listPageSize, controller.signal);
  assert.equal(page.unreadCount, 79);
  assert.equal(page.total, 98);
  assert.equal(pageLinks(1, Math.ceil(page.total / listPageSize)).at(-1), 10);
});

test("demo history returns fifteen unique notifications across two pages", () => {
  const first = demoNotificationPage("demo", 0, listPageSize);
  assert.equal(first.items.length, 10);
  assert.equal(first.total, 15);
  const second = demoNotificationPage("demo", listPageSize, listPageSize);
  assert.equal(second.items.length, 5);
  assert.equal(second.total, first.total);
  const items = [...first.items, ...second.items];
  assert.equal(new Set(items.map(({ id }) => id)).size, 15);
  assert.equal(items.filter(({ readAt }) => !readAt).length, first.unreadCount);
});

test("notification pagination preserves opaque cursor bytes", async () => {
  const cursor = "opaque+/=& cursor";
  /**
   * Проверяет передачу курсора при загрузке следующей страницы уведомлений.
   *
   * @param input — адрес запроса к API.
   */
  globalThis.fetch = async (input) => {
    const url = new URL(input, "https://synthetic.invalid");
    assert.equal(url.searchParams.get("cursor"), cursor);
    assert.equal(url.searchParams.get("limit"), "15");
    assert.equal([...url.searchParams.keys()].length, 2);
    return Response.json({ items: [], nextCursor: null, unreadCount: 0 });
  };
  await api.notifications(cursor, undefined, 15);
});

test("notification callers without an explicit size keep the previous default", async () => {
  /**
   * Проверяет использование стандартного лимита в 30 уведомлений.
   *
   * @param input — адрес запроса к API.
   */
  globalThis.fetch = async (input) => {
    assert.equal(
      new URL(input, "https://synthetic.invalid").searchParams.get("limit"),
      "30",
    );
    return Response.json({ items: [], nextCursor: null, unreadCount: 0 });
  };
  await api.notifications();
});
