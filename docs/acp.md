# Using an ACP agent with Wit

This experimental transport connects the model engine directly to an Agent Client Protocol v1 process over stdio. It is off until you create a profile and select it as a model. It needs no HTTP listener, plugin installation or API key in Godwit.

## Trust and mail

Treat a profile like an executable. Use only a program and arguments that you trust. Review the provider's terms, retention policy and where it sends prompts before using real mail. A local process may call a cloud model, keep a session log, use built-in tools or make several requests per turn. Godwit cannot identify or approve the agent's downstream hosts. Selecting a profile for an automatic task can send mail without another interaction.

Godwit applies the configured cloud masking policy before launching the agent. It starts in a fresh working directory, advertises no filesystem or terminal capabilities, rejects agent permission requests and refuses unrecognized tool notifications. These protocol choices do not sandbox a process running as the current user. Disable other tools and servers in the agent. Allow only the session’s Godwit tools and any required local tool discovery function. A text-only mode cannot search mail. Use its CLI to sign in and keep credentials out of the profile.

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

## Tools in Wit

The agent chooses whether and how to search. Each tool-enabled Wit session supplies one stdio MCP server named `godwit` in ACP `session/new`. Its list comes from the current request and includes the built-ins, plugin tools and MCP tools enabled for that conversation. An agent may expose these under names such as `godwit_search_mail`. When asking about invoices from a sender, the model can search, examine only relevant messages and read a supported attachment. Check the tool events and citations in Wit to see what it actually accessed. A search returns up to 20 results. Tool-free tasks and model discovery get no MCP server.

The stdio child relays one private Unix socket connection to this session. Only the active prompt can call tools. Each turn binds fresh permissions, citations, limits and audit callbacks. No general Local API credentials or HTTP listener are needed. Godwit restores placeholders, checks parameters, applies the usual Wit gate and records tool events. Tool outputs and replayed history follow the model masking policy. ACP progress notifications and ordinary response text never execute tools.

Approval interrupts the agent. Godwit saves the pending call and shows its own approval UI. After a decision, a new agent process receives the outcome in the conversation transcript. Wit can propose a draft but cannot send it. Agent-side permission requests are always refused. Configure a dedicated mode that can invoke the Godwit MCP tools without an extra agent permission prompt.

## Limits

Wit keeps up to three idle agent processes for five minutes after their last successful turn. Each belongs to one conversation. A new session receives system instructions, history and the question as a labeled text transcript with no protocol-level role separation. A follow-up sends only the new question and its context alongside the tool instructions. The agent can use previous answers and tool results. Ask for a fresh lookup to verify current state. Godwit does not cache mailbox queries between turns.

A change to the fitted history, system instructions, profile, model, effort, masking policy or advertised tools prevents reuse. Repeatedly selecting the same model and effort keeps the session. Unrelated settings changes do too. Learning a new sensitive value invalidates earlier context. Deleting a conversation or its parent draft releases the idle process. Unexpected text or tool activity received while idle invalidates the session. Cancellations, failures and approval interruptions discard the active session. Godwit does not automatically replay an in-flight prompt after a disconnect. Discovery and standalone requests use separate processes. Closing Godwit releases its sessions. The agent may have its own retention policy.

The ACP client requires support for session-provided stdio MCP and recognizable tool names in notifications. Agents that ignore these servers will not have mailbox access. The executable must be trusted. A tool announcement is a progress signal and cannot enforce the behavior of an arbitrary local process.

Tool calls are serialized. Wit allows 20 calls per drive, including invalid attempts. Exceeding the limit stops that drive. Raw binary attachments, judge operations, token accounting and restoring agent sessions across restarts are unsupported. Use the `read_attachment` tool for text extraction.

The existing model picker identifies the profile as `plugin/godwit-acp/example`. The reserved namespace routes directly to the engine. Installed plugins cannot register ACP commands. See [ADR 0033](adr/0033-antigravity-native-plugin-and-plugin-login.md) for the earlier decision to keep ACP in a plugin. This proposal revisits the transport boundary while leaving provider-specific login and terms outside Godwit.
