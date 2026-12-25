// One Codex session home serves one model service. A login file keeps the CLI's
// own OpenAI provider; a bearer Provider gets a dedicated provider entry so its
// key only ever travels to the declared endpoint.
const provider = 'connectops'
const keyVariable = 'CONNECTOPS_MODEL_API_KEY'

export function codexSettings(auth, endpoint) {
  const settings = 'cli_auth_credentials_store = "file"\n'
  if (typeof auth.apiKey !== 'string') return { settings, authFile: auth }
  return {
    settings: settings +
      `model_provider = "${provider}"\n\n[model_providers.${provider}]\n` +
      `name = "ConnectOps Provider"\nbase_url = "${endpoint}"\nwire_api = "responses"\n` +
      `requires_openai_auth = false\nenv_key = "${keyVariable}"\n`,
    apiKey: auth.apiKey,
    keyVariable,
  }
}
