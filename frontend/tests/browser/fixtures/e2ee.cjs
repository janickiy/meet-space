const assert = require("node:assert/strict");
const { randomUUID } = require("node:crypto");
// Only the server is simulated. Each browser context owns a real IndexedDB,
// Web Crypto keys, MLS state, and its own copy of the application modules.
/**
 * Создаёт хранилище устройств, сессий и сообщений для тестов шифрования.
 *
 * @param users — идентификаторы участников.
 * @param conversation — идентификатор переписки.
 * @param encrypted — включена ли защита в начале теста.
 */
function fixture(users, conversation, encrypted = false) {
  const devices = new Map(users.map((id) => [id, []]));
  const sessions = new Map();
  const items = [];
  const requests = [];
  let sessionId = null;
  const base = "/api/v1/conversations/" + conversation;
  /**
   * Формирует описание участника и его устройств.
   *
   * @param userId — идентификатор пользователя.
   * @param includePackage — включить ли пакет открытых ключей.
   */
  const member = (userId, includePackage = false) => ({
    userId,
    rootKey: devices.get(userId)[0]?.rootKey || "",
    devices: devices.get(userId).map(({ packages, rootKey, ...device }) => ({
      ...device,
      remaining: packages.length,
      ...(includePackage ? { package: packages[0] } : {}),
    })),
  });

  /**
   * Обрабатывает запросы к тестовым устройствам, сеансам и сообщениям.
   *
   * @param request — перехваченный HTTP-запрос.
   * @param userId — идентификатор пользователя.
   */
  function respond(request, userId) {
    const url = new URL(request.url());
    const endpoint = url.pathname;
    const method = request.method();
    requests.push(request.url(), request.postData() || "");
    assert.equal(request.headers().authorization, "Bearer " + userId);
    const body = method === "GET" ? null : request.postDataJSON();
    if (endpoint === "/api/v1/e2ee/devices") {
      if (method === "GET") return member(userId);
      assert.equal(method, "POST");
      const current = devices.get(userId);
      if (current.length) assert.equal(current[0].rootKey, body.rootKey);
      assert.ok(body.certificate && body.packages.length > 0);
      current.push({ ...body, userId });
      sessionId = null;
      return {};
    }
    if (endpoint === base + "/members" && method === "GET")
      return { items: users.map((id) => ({ id })) };
    if (endpoint === base && users.length !== 2 && method === "GET")
      return {
        item: { id: conversation, type: "group", e2eeEnabled: encrypted },
      };
    if (endpoint === base && method === "GET")
      return {
        item: {
          id: conversation,
          type: "direct",
          peer: { id: users.find((id) => id !== userId) },
        },
      };
    if (endpoint === base + "/e2ee" && method === "GET")
      return {
        enabled: encrypted || sessions.size > 0,
        sessionId,
        members: users.map((id) => member(id, true)),
      };
    if (endpoint === base + "/e2ee/sessions" && method === "POST") {
      assert.equal(sessionId, null);
      const targets = [...devices.values()]
        .flat()
        .filter((d) => d.deviceId !== body.deviceId);
      assert.equal(body.recipients.length, targets.length);
      for (const target of targets) {
        const recipient = body.recipients.find(
          (r) => r.deviceId === target.deviceId,
        );
        assert.equal(recipient.packageId, target.packages.shift().id);
      }
      sessionId = body.sessionId;
      sessions.set(sessionId, {
        ...body,
        members: users.map((id) => member(id)),
      });
      return {};
    }
    if (endpoint.startsWith(base + "/e2ee/sessions/") && method === "GET") {
      const session = sessions.get(endpoint.split("/").pop());
      const id = url.searchParams.get("deviceId");
      assert.ok(devices.get(userId).some((device) => device.deviceId === id));
      if (!session.recipients.some((recipient) => recipient.deviceId === id))
        return null;
      return session;
    }
    if (endpoint === base + "/messages" && method === "GET")
      return {
        items,
        nextCursor: null,
        unreadCount: 0,
        lastReadMessageId: null,
      };
    const creating = endpoint === base + "/messages" && method === "POST";
    if (
      creating ||
      (endpoint.startsWith(base + "/messages/") && method === "PATCH")
    ) {
      assert.equal(body.text, "");
      assert.equal(body.e2eeSessionId, sessionId);
      assert.ok(
        devices.get(userId).some((d) => d.deviceId === body.e2eeDeviceId),
      );
      const frame = Buffer.from(body.ciphertext, "base64");
      assert.deepEqual([...frame.subarray(0, 4)], [0, 1, 0, 2]);
      requests.push(frame.toString("utf8"));
      const item = creating
        ? {
            id: randomUUID(),
            senderName: "Собеседник",
            createdAt: new Date().toISOString(),
            updatedAt: new Date().toISOString(),
            sequence: String(items.length + 1),
            conversationId: conversation,
            clientRequestId: body.clientRequestId,
            senderId: userId,
            version: 0,
            deletedAt: null,
            attachments: [],
            replyTo: null,
            text: "",
          }
        : items.find((m) => m.id === endpoint.split("/").pop());
      assert.equal(item.senderId, userId);
      if (creating) items.push(item);
      else assert.equal(body.expectedVersion, item.version);
      item.version++;
      item.ciphertext = body.ciphertext;
      item.e2eeSessionId = body.e2eeSessionId;
      item.e2eeDeviceId = body.e2eeDeviceId;
      return { item };
    }
    throw new Error("Unexpected request: " + method + " " + endpoint);
  }
  return { respond, items, requests, sessions, devices, member };
}

module.exports = { fixture };
