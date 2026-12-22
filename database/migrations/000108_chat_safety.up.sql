CREATE TABLE safety_user_blocks (
  blocker_user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  blocked_user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  PRIMARY KEY (blocker_user_id, blocked_user_id),
  CHECK (blocker_user_id <> blocked_user_id)
);

CREATE INDEX safety_user_blocks_target ON safety_user_blocks (blocked_user_id);

CREATE TABLE safety_reports (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  reporter_user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  target_user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  conversation_id uuid REFERENCES conversations(id) ON DELETE CASCADE,
  conference_id uuid REFERENCES conferences(id) ON DELETE CASCADE,
  message_id uuid REFERENCES conversation_messages(id) ON DELETE CASCADE,
  conference_message_id uuid REFERENCES chat_messages(id) ON DELETE CASCADE,
  reason text NOT NULL CHECK (char_length(btrim(reason)) BETWEEN 1 AND 500),
  created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  reviewed_at timestamptz,
  CHECK (reporter_user_id <> target_user_id),
  CHECK (num_nonnulls(conversation_id, conference_id) = 1),
  CHECK (message_id IS NULL OR conversation_id IS NOT NULL),
  CHECK (conference_message_id IS NULL OR conference_id IS NOT NULL)
);

CREATE INDEX safety_reports_queue ON safety_reports (created_at DESC, id DESC) WHERE reviewed_at IS NULL;
CREATE INDEX safety_reports_reporter ON safety_reports (reporter_user_id);
CREATE INDEX safety_reports_target ON safety_reports (target_user_id);
CREATE UNIQUE INDEX safety_reports_open_user
  ON safety_reports (reporter_user_id, target_user_id, conversation_id) WHERE message_id IS NULL AND reviewed_at IS NULL;
CREATE UNIQUE INDEX safety_reports_open_message
  ON safety_reports (reporter_user_id, message_id) WHERE message_id IS NOT NULL AND reviewed_at IS NULL;

CREATE UNIQUE INDEX safety_reports_open_conference_user
  ON safety_reports (reporter_user_id, target_user_id, conference_id) WHERE conference_message_id IS NULL AND reviewed_at IS NULL;
CREATE UNIQUE INDEX safety_reports_open_conference_message
  ON safety_reports (reporter_user_id, conference_message_id) WHERE conference_message_id IS NOT NULL AND reviewed_at IS NULL;
