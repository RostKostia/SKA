-- Light, dark or follow the device. Saved per user so the choice follows them to another browser.
ALTER TABLE users
    ADD COLUMN theme text NOT NULL DEFAULT 'system' CHECK (theme IN ('light', 'dark', 'system'));
