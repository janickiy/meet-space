CREATE TABLE chat_message_reactions (
    conference_id uuid NOT NULL,
    message_id uuid NOT NULL,
    user_id uuid NOT NULL,
    emoji text NOT NULL CHECK (emoji IN ('👍', '❤️', '😂', '😮', '😢', '🙏')),
    PRIMARY KEY (message_id, user_id),
    FOREIGN KEY (conference_id, message_id) REFERENCES chat_messages(conference_id, id) ON DELETE CASCADE,
    FOREIGN KEY (conference_id, user_id) REFERENCES conference_participants(conference_id, user_id) ON DELETE CASCADE
);

CREATE INDEX chat_message_reactions_member ON chat_message_reactions (conference_id, user_id);

CREATE TABLE conversation_message_reactions (
    conversation_id uuid NOT NULL,
    message_id uuid NOT NULL,
    user_id uuid NOT NULL,
    emoji text NOT NULL CHECK (emoji IN ('👍', '❤️', '😂', '😮', '😢', '🙏')),
    PRIMARY KEY (message_id, user_id),
    FOREIGN KEY (conversation_id, message_id) REFERENCES conversation_messages(conversation_id, id) ON DELETE CASCADE,
    FOREIGN KEY (conversation_id, user_id) REFERENCES conversation_members(conversation_id, user_id) ON DELETE CASCADE
);

CREATE INDEX conversation_message_reactions_member ON conversation_message_reactions (conversation_id, user_id);
