UPDATE llm_provider_configs
SET default_model = 'gpt-4o',
    updated_at    = now()
WHERE provider_type = 'openai'
  AND default_model = 'gpt-6-luna'
  AND rtrim(base_url, '/') = 'https://api.openai.com/v1';
