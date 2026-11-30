-- A hidden message belongs to the conversation the model reads and to nothing a
-- person sees: the update that wakes an agent when its background work ended.
ALTER TABLE session_messages ADD COLUMN IF NOT EXISTS hidden BOOLEAN NOT NULL DEFAULT FALSE;

-- The updates written before the column existed. Both ends of the text, so a
-- message quoting one of them is left alone.
UPDATE session_messages
SET hidden = TRUE
WHERE role = 'user'
  AND content LIKE '**Background update:**%'
  AND content LIKE '%This message was sent by the system, not typed by the user: %'
  AND rtrim(content, E' \n') LIKE '%Anything that spends model calls still needs the user''s yes.';
