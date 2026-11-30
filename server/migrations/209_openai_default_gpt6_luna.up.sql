-- OpenAI shuts gpt-4o down on 2027-01-14 and names gpt-6-luna its replacement.
-- Migration 018 and the board seed gave every install gpt-4o as the OpenAI
-- default. Move only rows still carrying that seeded value against OpenAI's own
-- endpoint: a gateway may keep serving gpt-4o. A model someone picked for an
-- agent is their choice and is left alone.
UPDATE llm_provider_configs
SET default_model = 'gpt-6-luna',
    updated_at    = now()
WHERE provider_type = 'openai'
  AND default_model = 'gpt-4o'
  AND rtrim(base_url, '/') = 'https://api.openai.com/v1';
