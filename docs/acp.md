# Using a local ACP agent for text generation

This experimental transport connects the model engine directly to an Agent Client Protocol v1 process over stdio. It is off until you create a profile and select it as a model. It needs no HTTP listener, plugin installation or API key in Godwit.

## Trust and mail

Treat a profile like an executable. Use only a program and arguments that you trust. Review the provider's terms, retention policy and where it sends prompts before using real mail. A local process may call a cloud model, keep a session log, use built-in tools or make several requests per turn. Godwit cannot identify or approve the agent's downstream hosts. Selecting a profile for an automatic task can send mail without another interaction.

Godwit applies the configured cloud masking policy before launching the agent. It starts in a fresh working directory, advertises no filesystem or terminal capabilities, supplies no MCP servers, rejects permission requests and stops on tool events. These protocol choices do not sandbox a process running as the current user. Configure a text-only mode in the agent itself. Use its CLI to sign in and keep credentials out of the profile.

## Configure a profile

On desktop open **Settings → Models → Add service → ACP**. Enter a display name and an absolute executable path. Supply space-separated arguments or a JSON string array for arguments containing spaces. **List models** starts the program to discover its model and mode IDs without sending a prompt. You can also enter IDs manually. Save the service and choose it for generation. Click an existing ACP row to edit or remove it. Profiles with a custom environment keep that environment and a fixed executable path. Use a new service to switch programs.

For manual configuration create a private regular file named `acp.json` at the root of the Godwit data directory. On Unix use mode 0600. Do not use symlinks. A model reference can only select an existing ID. It cannot supply commands or arguments.

```json
{
  "agents": [
    {
      "id": "example",
      "name": "Example",
      "command": "/absolute/path/to/agent",
      "args": ["acp"],
      "timeoutSeconds": 180
    }
  ]
}
```

Use the actual path and arguments of your agent. No shell expands the values. IDs must be unique lowercase words or numbers separated by hyphens. Optional fields include a string map named `env`, a session `mode` and a `model`. The default timeout is 180 seconds, with an upper bound of 3600. Add another profile with its own ID to expose another model.

Opening the model picker only reads the file. From a generated checkout, run `go run ./cmd/godwit-acp-list /path/to/acp.json example` to start one agent and inspect its advertised choices without sending a prompt. Use the exact IDs returned by the agent. The client prefers session config options and supports legacy mode and model selectors. Omitting a selector keeps the agent's default. An unavailable requested selection fails the run.

Select **ACP · Example** in model settings. Test it using synthetic content first. The model test sends a short prompt and may incur fees. If editing the file outside the app, reopen settings to refresh the model list.

## Reading mail in Wit

For a direct request like “总结今天的未读邮件” or “Summarize today's unread emails”, Wit searches synced mail before generation. It applies local calendar boundaries and read status through the usual gated, audited `search_mail` and `get_message` tools. It passes the matching context through the same masking policy as the rest of the transcript. An empty search is answered locally. Reading a message for a summary does not mark it as seen.

The built-in matching covers simple Chinese and English requests for a date range or unread mail. It does not plan arbitrary queries. For additional filters, use Godwit search and quote the desired messages in Wit. Quoted messages and earlier turns cannot initiate a new lookup. One search returns at most the 20 newest matches. Each mail block is clipped at 5,000 characters. Once the context reaches about 48 KB, further matches use snippets.

## Limits

Each request uses a fresh session and process. System instructions, history and the question travel as a labeled text transcript with no protocol-level role separation. Only text response chunks for the active session are forwarded. This path does not support agent-directed tool execution, resuming tool calls, binary attachments, judge operations, token accounting or persistent sessions. A tool-capable task may need another model.

The existing model picker identifies the profile as `plugin/godwit-acp/example`. The reserved namespace routes directly to the engine. Installed plugins cannot register ACP commands. See [ADR 0033](adr/0033-antigravity-native-plugin-and-plugin-login.md) for the earlier decision to keep ACP in a plugin. This proposal revisits the transport boundary while leaving provider-specific login and terms outside Godwit.
