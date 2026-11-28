-- Chats belong to reminder campaigns. There is no chat that lists everything: clicking Remind on an
-- invoice opens that invoice's campaign (making it if there is none), and each campaign has exactly
-- one chat of its own.

CREATE TABLE campaigns (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    invoice_id uuid        NOT NULL UNIQUE REFERENCES invoices (id) ON DELETE CASCADE, -- one campaign per invoice
    created_by uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- The unique key on the campaign id: a campaign has one chat, and a chat belongs to one campaign.
CREATE TABLE campaign_chats (
    campaign_id uuid PRIMARY KEY REFERENCES campaigns (id) ON DELETE CASCADE
);

CREATE FUNCTION campaigns_make_chat() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO campaign_chats (campaign_id) VALUES (NEW.id);
    RETURN NEW;
END $$;
CREATE TRIGGER campaigns_make_chat AFTER INSERT ON campaigns FOR EACH ROW EXECUTE FUNCTION campaigns_make_chat();

-- A message is in one campaign's chat. Messages from before campaigns (campaign_id NULL) are kept but
-- no route lists them.
ALTER TABLE chat_messages ADD COLUMN campaign_id uuid REFERENCES campaign_chats (campaign_id) ON DELETE CASCADE;
CREATE INDEX chat_messages_campaign_idx ON chat_messages (campaign_id, created_at, id);
