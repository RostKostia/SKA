DROP INDEX chat_messages_campaign_idx;
ALTER TABLE chat_messages DROP COLUMN campaign_id;
DROP TRIGGER campaigns_make_chat ON campaigns;
DROP FUNCTION campaigns_make_chat();
DROP TABLE campaign_chats;
DROP TABLE campaigns;
