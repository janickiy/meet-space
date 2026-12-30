import assert from "node:assert/strict";
import { test } from "node:test";
import {
  conferenceLink,
  notificationLink,
  personalInfoLink,
} from "../src/navigation.ts";

test("conference links distinguish active rooms from past meetings", () => {
  assert.equal(
    conferenceLink({ id: "room/1?#", status: "active" }),
    "/meetings/room%2F1%3F%23",
  );
  for (const status of ["finished", "cancelled"]) {
    assert.equal(
      conferenceLink({ id: "room", status }),
      "/conferences?view=past",
    );
  }
});

test("personal links preserve filters and replace stale profile parameters", () => {
  const search = "?folder=a%2Bb&view=old&profile=old&filter=one&filter=two";
  assert.equal(
    personalInfoLink("a/b", search, true, "user & 1"),
    "/personal/a%2Fb?folder=a%2Bb&filter=one&filter=two&view=info&profile=user+%26+1",
  );
  assert.equal(
    personalInfoLink("", search),
    "/personal?folder=a%2Bb&filter=one&filter=two",
  );
  assert.equal(
    personalInfoLink("id", "?view=info&profile=old"),
    "/personal/id",
  );
});

test("message links prefer personal chats and encode message ids only once", () => {
  const type = "chat.message";
  const payload = { conferenceId: "room/2", messageId: "a+b & #" };
  assert.equal(
    notificationLink({ type, payload }),
    "/meetings/room%2F2?chat=1&message=a%2Bb+%26+%23",
  );
  assert.equal(
    notificationLink({ type, payload: { ...payload, conversationId: "c/1" } }),
    "/personal/c%2F1?message=a%2Bb+%26+%23",
  );
  assert.equal(
    notificationLink({ type, payload: { conversationId: "c" } }),
    "/personal/c",
  );
  assert.equal(
    notificationLink({ type, payload: { conferenceId: "room" } }),
    "/meetings/room?chat=1",
  );
});

test("notifications fall back to the inbox when the target is missing", () => {
  for (const type of [
    "chat.message",
    "recording.ready",
    "conference.finished",
  ]) {
    assert.equal(notificationLink({ type, payload: {} }), "/notifications");
  }
  const payload = { conferenceId: "room/2" };
  assert.equal(
    notificationLink({ type: "conference.invited", payload }),
    "/conferences/room%2F2",
  );
  assert.equal(
    notificationLink({
      type: "recording.ready",
      payload: { ...payload, recordingId: "video" },
    }),
    "/conferences?view=past",
  );
  for (const type of ["conference.cancelled", "conference.finished"]) {
    assert.equal(notificationLink({ type, payload }), "/conferences?view=past");
  }
});
