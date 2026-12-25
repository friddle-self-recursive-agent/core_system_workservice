import { test } from 'node:test'
import assert from 'node:assert/strict'
import { codexSettings } from './codex_settings.mjs'

const login = { tokens: { access_token: 'fixture' }, OPENAI_API_KEY: null }

test('a login file keeps the CLI provider and gains no bearer entry', () => {
  const out = codexSettings(login, '')
  assert.deepEqual(out.authFile, login)
  assert.equal(out.apiKey, undefined)
  assert.equal(out.settings, 'cli_auth_credentials_store = "file"\n')
})

test('a bearer Provider becomes the only model service of the session', () => {
  // The key reaches Codex through the child environment, so it needs no TOML escaping.
  const key = 'fixture"\\key'
  const out = codexSettings({ apiKey: key, baseUrl: 'https://example.invalid/v1' }, 'https://example.invalid/v1')
  assert.equal(out.authFile, undefined)
  assert.equal(out.apiKey, key)
  assert.equal(out.keyVariable, 'CONNECTOPS_MODEL_API_KEY')
  assert.equal(out.settings, [
    'cli_auth_credentials_store = "file"',
    'model_provider = "connectops"',
    '',
    '[model_providers.connectops]',
    'name = "ConnectOps Provider"',
    'base_url = "https://example.invalid/v1"',
    'wire_api = "responses"',
    'requires_openai_auth = false',
    'env_key = "CONNECTOPS_MODEL_API_KEY"',
    '',
  ].join('\n'))
})
