import assert from "node:assert/strict";
import { test } from "node:test";
import { QueryClient } from "@tanstack/react-query";
import { observeConversationNotifications } from "../src/conversationNotifications.ts";

test("notification settings update both chat types in every cached view", () => {
  const client = new QueryClient();
  const userId = "fixture-user";
  const direct = { id: "shared-id", type: "direct", historyClearedThrough: 15 };
  const group = { id: "shared-id", type: "group", memberCount: 3 };
  const meeting = { type: "conference", item: { id: "shared-id" } };
  const detail = ["personal-detail", group.id, userId];
  const summary = ["personal-summary", userId];
  const list = ["personal-list", userId, {}];
  const folderItems = ["folder-items", userId, "folder-a", {}];
  const candidates = ["folder-candidates", userId, "folder-a", {}];
  const anotherAccount = ["personal-summary", "another-user"];
  const personalPage = { items: [group, direct], unreadCount: 4 };
  const folderPage = {
    items: [group, direct]
      .map((item) => ({
        type: "conversation",
        item,
        inFolder: true,
      }))
      .concat(meeting),
    nextCursor: "two",
  };
  client.setQueryData(detail, { item: group });
  client.setQueryData(summary, personalPage);
  client.setQueryData(list, { pages: [personalPage], pageParams: [undefined] });
  client.setQueryData(anotherAccount, personalPage);
  for (const key of [folderItems, candidates])
    client.setQueryData(key, { pages: [folderPage], pageParams: [undefined] });

  const cancelled = [];
  /**
   * Запоминает ключи кеша для проверки отмены запросов.
   *
   * @param filters — фильтр с ключом запроса queryKey.
   */
  client.cancelQueries = async ({ queryKey }) => {
    cancelled.push(queryKey);
  };
  observeConversationNotifications(client, direct.id, userId, "direct", false);
  assert.deepEqual(client.getQueryData(detail), { item: group });
  assert.deepEqual(cancelled, []);
  observeConversationNotifications(
    client,
    group.id,
    userId,
    "group",
    false,
    true,
  );

  const expectedGroup = { ...group, notificationsEnabled: false };
  const expectedDirect = { ...direct, notificationsEnabled: false };
  const expectedList = {
    ...personalPage,
    items: [expectedGroup, expectedDirect],
  };
  assert.deepEqual(client.getQueryData(detail), { item: expectedGroup });
  assert.deepEqual(client.getQueryData(summary), expectedList);
  assert.deepEqual(client.getQueryData(list).pages, [expectedList]);
  assert.deepEqual(client.getQueryData(anotherAccount), personalPage);
  for (const key of [folderItems, candidates])
    assert.deepEqual(client.getQueryData(key).pages, [
      {
        ...folderPage,
        items: [
          { ...folderPage.items[0], item: expectedGroup },
          { ...folderPage.items[1], item: expectedDirect },
          meeting,
        ],
      },
    ]);
  assert.deepEqual(cancelled, [
    ["personal-list", userId],
    summary,
    folderItems.slice(0, 2),
    candidates.slice(0, 2),
    detail,
  ]);
});
